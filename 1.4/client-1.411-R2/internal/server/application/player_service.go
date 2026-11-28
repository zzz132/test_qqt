// Package application contains client-independent server use cases.
//
// The legacy protocol adapters in server/probe are deliberately thin users of
// these services. Business rules in this package can therefore be exercised
// without launching Client.exe or constructing encrypted QQTang packets.
package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// ProfileRepository owns durable account projections only.
type ProfileRepository interface {
	LoadOrCreate(context.Context, uint32, game.PlayerProfile) (game.PlayerProfile, error)
	Load(context.Context, uint32) (game.PlayerProfile, error)
	Save(context.Context, uint32, game.PlayerProfile) error
	SaveProfiles(context.Context, map[uint32]game.PlayerProfile) error
}

// InventoryRepository owns account item quantities and transactional buys.
type InventoryRepository interface {
	InventoryKindCount(context.Context, uint32, time.Time) (int, error)
	SetInventoryItem(context.Context, uint32, game.ItemInfo) error
	InventoryItem(context.Context, uint32, uint16) (game.ItemInfo, bool, error)
	PurchaseInventoryItem(context.Context, uint32, game.ItemInfo, uint32, bool) (game.PlayerProfile, error)
	ActivateVIPCard(context.Context, uint32, uint16, time.Time) ([]game.ItemInfo, time.Time, error)
	ActivatePurpleDiamondCard(context.Context, uint32, uint16, string, time.Time) (persistence.PurpleCardUseResult, []game.ItemInfo, error)
	ActivateTimedEffect(context.Context, uint32, string, uint16, time.Time, time.Duration) (uint32, time.Time, error)
	ConsumeInventoryItems(context.Context, []persistence.InventoryConsumption) (map[uint32][]game.ItemInfo, error)
	ExchangeInventoryItems(context.Context, uint32, []persistence.InventoryConsumption, []game.ItemInfo) ([]game.ItemInfo, error)
}

// CraftRepository owns atomic forge/combine inventory transactions.
type CraftRepository interface {
	ApplyAvatarForge(context.Context, uint32, craftcatalog.ForgePlan) (game.ItemInfo, uint32, error)
	ApplyCombineRecipe(context.Context, uint32, craftcatalog.CombineRecipe) ([]game.ItemInfo, error)
	ApplyCombineBatch(context.Context, uint32, craftcatalog.CombineRecipe, uint32, string) ([]game.ItemInfo, error)
	LearnCombineRecipe(context.Context, uint32, craftcatalog.CombineRecipe) (game.ItemInfo, error)
	ReconcileLearnedRecipes(context.Context, uint32, *craftcatalog.CombineCatalog) error
}

// EquipmentRepository owns role-specific loadout assignments.
type EquipmentRepository interface {
	LoadEquipment(context.Context, uint32) ([]equipment.Assignment, error)
	ApplyEquipmentChanges(context.Context, uint32, []equipment.Change) error
	ReconcileLegacyEquipment(context.Context, uint32, []equipment.Change, []uint16) error
	SaveItemStatusChanges(context.Context, uint32, []game.ItemInfo, []equipment.Change) error
}

// PetRepository owns independent pet entities and pet-item transactions.
type PetRepository interface {
	ListPets(context.Context, uint32) ([]game.PetInfo, error)
	GrantPet(context.Context, uint32, uint32, string) (game.PetInfo, error)
	DeletePet(context.Context, uint32, uint32) (bool, error)
	ReleasePet(context.Context, uint32, uint32) (persistence.PetReleaseResult, error)
	AdoptPetFromInventory(context.Context, uint32, uint16, uint32, string) (game.PetInfo, uint32, error)
	LearnPetSkillFromInventory(context.Context, uint32, uint32, uint16, byte, byte) (game.PetInfo, uint32, error)
	FeedPetFromInventory(context.Context, uint32, uint32, uint16, petcatalog.FoodEffect, []uint32) (game.PetInfo, uint32, error)
	SetPetActive(context.Context, uint32, uint32, bool) (game.PetInfo, error)
	RenamePet(context.Context, uint32, uint32, string) (game.PetInfo, error)
}

// PlayerRepository composes the capability-specific persistence contracts used
// by the current facade. PlayerStore satisfies it; future smaller application
// services can depend on only the capability they actually need.
type PlayerRepository interface {
	ProfileRepository
	InventoryRepository
	CraftRepository
	EquipmentRepository
	PetRepository
}

type PlayerService struct {
	repository                PlayerRepository
	equipment                 *equipment.Catalog
	gameplayCompatibilityMode bool
	rewardRunNonce            string
	playerMu                  sync.Map // uint32 UIN -> *sync.Mutex
	petRounds                 sync.Map // uint32 UIN -> petRound, protected by playerMu
	petCare                   sync.Map // uint32 UIN -> petCareClock, protected by playerMu
	adventureDeferred         sync.Map // adventureDeferredKey -> captured request until its escrow transaction commits
}

func NewPlayerService(repository PlayerRepository, equipmentCatalog *equipment.Catalog, compatibilityMode ...bool) (*PlayerService, error) {
	if repository == nil {
		return nil, fmt.Errorf("player service requires a repository")
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, fmt.Errorf("generate match reward process nonce: %w", err)
	}
	return &PlayerService{repository: repository, equipment: equipmentCatalog, rewardRunNonce: hex.EncodeToString(nonce[:]),
		gameplayCompatibilityMode: len(compatibilityMode) > 0 && compatibilityMode[0]}, nil
}

// LoadOrCreate returns the client-facing profile projection. Durable inventory
// ownership stays account-scoped, while equipped state is projected from the
// role-specific loadout table.
func (service *PlayerService) LoadOrCreate(ctx context.Context, uin uint32, seed game.PlayerProfile) (game.PlayerProfile, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	profile, err := service.repository.LoadOrCreate(ctx, uin, seed)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	return service.projectEquipmentLocked(ctx, uin, profile)
}

func (service *PlayerService) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.loadLocked(ctx, uin)
}

func (service *PlayerService) loadLocked(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	profile, err := service.repository.Load(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	return service.projectEquipmentLocked(ctx, uin, profile)
}

func (service *PlayerService) Save(ctx context.Context, uin uint32, profile game.PlayerProfile) error {
	if service == nil || service.repository == nil {
		return fmt.Errorf("player service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.repository.Save(ctx, uin, profile)
}

// UpdateProfile holds the same account lock as purchases and settlement from
// the initial read through the final save. Callers change only requested
// fields; unrelated inventory and progression come from the current record.
func (service *PlayerService) UpdateProfile(ctx context.Context, uin uint32, update func(*game.PlayerProfile) error) (game.PlayerProfile, error) {
	if service == nil || service.repository == nil || update == nil {
		return game.PlayerProfile{}, fmt.Errorf("profile update requires a player service and update function")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	profile, err := service.repository.Load(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	previousIdentity := profile.Identity
	if err := update(&profile); err != nil {
		return game.PlayerProfile{}, err
	}
	save := service.repository.Save
	if profile.Identity != previousIdentity {
		if managed, ok := service.repository.(interface {
			SaveWithManagedIdentity(context.Context, uint32, game.PlayerProfile) error
		}); ok {
			save = managed.SaveWithManagedIdentity
		}
	}
	if err := save(ctx, uin, profile); err != nil {
		return game.PlayerProfile{}, err
	}
	profile, err = service.repository.Load(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, fmt.Errorf("reload updated profile for UIN %d: %w", uin, err)
	}
	return service.projectEquipmentLocked(ctx, uin, profile)
}

// UpdateStoredProfile edits durable fields without requesting a wire/equipment
// projection after commit. Moderation must know whether Save committed: a
// failed optional post-save reload must not leave a banned player connected.
func (service *PlayerService) UpdateStoredProfile(ctx context.Context, uin uint32, update func(*game.PlayerProfile) error) error {
	if service == nil || service.repository == nil || update == nil {
		return fmt.Errorf("profile update requires a player service and update function")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	profile, err := service.repository.Load(ctx, uin)
	if err != nil {
		return err
	}
	if err = update(&profile); err != nil {
		return err
	}
	return service.repository.Save(ctx, uin, profile)
}

// ConsumeInventoryItems serializes every involved account in stable UIN order,
// performs one repository transaction, and returns fresh profile projections.
func (service *PlayerService) ConsumeInventoryItems(ctx context.Context, requests []persistence.InventoryConsumption) (map[uint32]game.PlayerProfile, error) {
	if service == nil || service.repository == nil {
		return nil, fmt.Errorf("player service is unavailable")
	}
	uins := make([]uint32, 0, len(requests))
	seen := make(map[uint32]struct{}, len(requests))
	for _, request := range requests {
		if _, exists := seen[request.UIN]; exists {
			continue
		}
		seen[request.UIN] = struct{}{}
		uins = append(uins, request.UIN)
	}
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	if _, err := service.repository.ConsumeInventoryItems(ctx, requests); err != nil {
		return nil, err
	}
	profiles := make(map[uint32]game.PlayerProfile, len(uins))
	for _, uin := range uins {
		profile, err := service.repository.Load(ctx, uin)
		if err != nil {
			return nil, fmt.Errorf("reload UIN %d after inventory consumption: %w", uin, err)
		}
		profile, err = service.projectEquipmentLocked(ctx, uin, profile)
		if err != nil {
			return nil, fmt.Errorf("project UIN %d after inventory consumption: %w", uin, err)
		}
		profiles[uin] = profile
	}
	return profiles, nil
}

// ExchangeInventoryItems applies an account-local consume/grant operation in
// one repository transaction. It is used by active functional props such as
// egg breaking, where consuming only the inputs or granting only the reward
// would corrupt the account after a crash.
func (service *PlayerService) ExchangeInventoryItems(ctx context.Context, uin uint32, consumes []persistence.InventoryConsumption, grants []game.ItemInfo) (game.PlayerProfile, []game.ItemInfo, error) {
	if service == nil || service.repository == nil || uin == 0 {
		return game.PlayerProfile{}, nil, fmt.Errorf("inventory exchange requires an available service and non-zero UIN")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	changed, err := service.repository.ExchangeInventoryItems(ctx, uin, consumes, grants)
	if err != nil {
		return game.PlayerProfile{}, nil, err
	}
	profile, err := service.repository.Load(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, nil, fmt.Errorf("reload UIN %d after inventory exchange: %w", uin, err)
	}
	profile, err = service.projectEquipmentLocked(ctx, uin, profile)
	if err != nil {
		return game.PlayerProfile{}, nil, fmt.Errorf("project UIN %d after inventory exchange: %w", uin, err)
	}
	return profile, changed, nil
}

// ActivateVIPCard serializes inventory consumption with other mutations for
// this account; checkout only grants the unstarted stock card.
func (service *PlayerService) ActivateVIPCard(ctx context.Context, uin uint32, stockID uint16, now time.Time) (game.PlayerProfile, []game.ItemInfo, time.Time, error) {
	if service == nil || service.repository == nil || uin == 0 {
		return game.PlayerProfile{}, nil, time.Time{}, fmt.Errorf("VIP activation service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	changed, expires, err := service.repository.ActivateVIPCard(ctx, uin, stockID, now)
	if err != nil {
		return game.PlayerProfile{}, nil, time.Time{}, err
	}
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, changed, expires, fmt.Errorf("reload UIN %d after VIP activation: %w", uin, err)
	}
	return profile, changed, expires, nil
}

// ActivatePurpleDiamondCard consumes one warehouse card and extends the timed
// identity under the same account lock used by shop purchases. The operation
// token makes a retransmitted request idempotent.
func (service *PlayerService) ActivatePurpleDiamondCard(ctx context.Context, uin uint32, stockID uint16, token string, now time.Time) (game.PlayerProfile, persistence.PurpleCardUseResult, []game.ItemInfo, error) {
	if service == nil || service.repository == nil || uin == 0 {
		return game.PlayerProfile{}, persistence.PurpleCardUseResult{}, nil, fmt.Errorf("purple card activation service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	receipt, changed, err := service.repository.ActivatePurpleDiamondCard(ctx, uin, stockID, token, now)
	if err != nil {
		return game.PlayerProfile{}, receipt, nil, err
	}
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, receipt, changed, fmt.Errorf("reload UIN %d after purple card activation: %w", uin, err)
	}
	return profile, receipt, changed, nil
}

// ActivateTimedCard consumes stock and loads the result while holding the
// same account lock used by purchases, discards, and profile saves.
func (service *PlayerService) ActivateTimedCard(ctx context.Context, uin uint32, itemID uint16, now time.Time) (game.PlayerProfile, []game.ItemInfo, time.Time, error) {
	kind, duration, ok := persistence.TimedEffectSpec(itemID)
	if service == nil || service.repository == nil || uin == 0 || !ok {
		return game.PlayerProfile{}, nil, time.Time{}, fmt.Errorf("invalid timed card activation")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	remaining, expires, err := service.repository.ActivateTimedEffect(ctx, uin, kind, itemID, now, duration)
	if err != nil {
		return game.PlayerProfile{}, nil, time.Time{}, err
	}
	changed := []game.ItemInfo{game.NewPermanentItemInfo(itemID, remaining)}
	profile, err := service.loadLocked(ctx, uin)
	return profile, changed, expires, err
}

func (service *PlayerService) ProjectEquipment(ctx context.Context, uin uint32, profile game.PlayerProfile) (game.PlayerProfile, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.projectEquipmentLocked(ctx, uin, profile)
}

// projectEquipmentLocked may reconcile one-time legacy equipment state and
// therefore is not a read-only helper. Every caller must own the UIN lock.
func (service *PlayerService) projectEquipmentLocked(ctx context.Context, uin uint32, profile game.PlayerProfile) (game.PlayerProfile, error) {
	if service == nil || service.repository == nil {
		return game.PlayerProfile{}, fmt.Errorf("player service is unavailable")
	}
	if service.equipment == nil {
		return cloneProfile(profile), nil
	}
	assignments, err := service.repository.LoadEquipment(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	// Older saves stored equipped state directly in ITEM_INFO.status/role_id.
	// The normalized loadout table is authoritative now, but silently clearing
	// those legacy flags would make passive platform effects (199/467/468) and
	// old cosmetics look selected in SQLite while disappearing at login. Import
	// only unambiguous, currently unoccupied role slots, then clear every legacy
	// status-1 equipment flag atomically. Existing normalized assignments always
	// win and 收藏柜 status 2 remains independent.
	legacyChanges, legacyItemIDs := service.legacyEquipmentReconciliation(profile.Inventory, assignments)
	if len(legacyItemIDs) != 0 {
		if err := service.repository.ReconcileLegacyEquipment(ctx, uin, legacyChanges, legacyItemIDs); err != nil {
			return game.PlayerProfile{}, fmt.Errorf("reconcile legacy equipment for UIN %d: %w", uin, err)
		}
		assignments, err = service.repository.LoadEquipment(ctx, uin)
		if err != nil {
			return game.PlayerProfile{}, err
		}
	}
	projected := cloneProfile(profile)
	projected.Inventory = service.equipment.ProjectInventory(projected.Inventory, assignments)
	return projected, nil
}

func (service *PlayerService) legacyEquipmentReconciliation(inventory []game.ItemInfo, assignments []equipment.Assignment) ([]equipment.Change, []uint16) {
	assignedItems := make(map[uint16]struct{}, len(assignments))
	occupied := make(map[string]struct{}, len(assignments))
	for _, assignment := range assignments {
		assignedItems[assignment.ItemID] = struct{}{}
		occupied[fmt.Sprintf("%d/%s", assignment.RoleID, assignment.Slot)] = struct{}{}
	}
	changes := make([]equipment.Change, 0)
	legacyItemIDs := make([]uint16, 0)
	seenLegacy := make(map[uint16]struct{})
	for _, item := range inventory {
		if item.ItemStatus != game.ItemStatusActive {
			continue
		}
		definition, recognized := service.lookupEquipment(item.ItemID)
		if !recognized {
			continue
		}
		if _, seen := seenLegacy[item.ItemID]; !seen {
			legacyItemIDs = append(legacyItemIDs, item.ItemID)
			seenLegacy[item.ItemID] = struct{}{}
		}
		if item.NumOfItem == 0 || item.ItemRoleID == 0 {
			continue
		}
		if _, assigned := assignedItems[item.ItemID]; assigned {
			continue
		}
		position := fmt.Sprintf("%d/%s", item.ItemRoleID, definition.Slot)
		if _, used := occupied[position]; used {
			continue
		}
		changes = append(changes, equipment.Change{
			RoleID: item.ItemRoleID, Slot: definition.Slot, ItemID: item.ItemID, Equipped: true,
		})
		assignedItems[item.ItemID] = struct{}{}
		occupied[position] = struct{}{}
	}
	return changes, legacyItemIDs
}

type PaymentMethod byte

const (
	PaymentQCoin PaymentMethod = iota
	PaymentQPoint
	PaymentGameMoney
	PaymentKubiGem
	PaymentVNet
)

type PurchaseStatus string

const (
	PurchaseSuccess           PurchaseStatus = "success"
	PurchaseUnknownCommodity  PurchaseStatus = "unknown_commodity"
	PurchaseExternalFunds     PurchaseStatus = "external_funds_unavailable"
	PurchaseUnsupportedMethod PurchaseStatus = "unsupported_payment"
	PurchaseInsufficientFunds PurchaseStatus = "insufficient_funds"
	PurchaseAlreadyOwned      PurchaseStatus = "already_owned"
	PurchaseInventoryFull     PurchaseStatus = "inventory_full"
)

type PurchaseResult struct {
	Status      PurchaseStatus
	Message     string
	Product     shopcatalog.Product
	Profile     game.PlayerProfile
	BalanceLeft uint32
}

// PurchaseCommodity is the authoritative local purchase use case. External
// currencies deliberately return a normal business rejection; only sugar
// currency mutates the SQLite account.
func (service *PlayerService) PurchaseCommodity(ctx context.Context, uin uint32, catalog *shopcatalog.Catalog, commodityID uint32, method PaymentMethod, mixed bool) (PurchaseResult, error) {
	return service.PurchaseCommodityQuantity(ctx, uin, catalog, commodityID, method, mixed, 1)
}

// PurchaseCommodityQuantity commits a complete basket or nothing. Quantity is
// the number of catalog bundles; both price and granted items are multiplied.
func (service *PlayerService) PurchaseCommodityQuantity(ctx context.Context, uin uint32, catalog *shopcatalog.Catalog, commodityID uint32, method PaymentMethod, mixed bool, quantity uint32) (PurchaseResult, error) {
	return service.PurchaseCommodityQuantityGuarded(ctx, uin, catalog, commodityID, method, mixed, quantity, nil)
}

// PurchaseCommodityQuantityGuarded acquires the current connection authority
// after waiting for the account mutation lock, immediately before persistence.
// Its per-login lease spans the transaction, not profile projection or delivery.
func (service *PlayerService) PurchaseCommodityQuantityGuarded(ctx context.Context, uin uint32, catalog *shopcatalog.Catalog, commodityID uint32, method PaymentMethod, mixed bool, quantity uint32, authorize func() (func(), error)) (PurchaseResult, error) {
	if service == nil || service.repository == nil {
		return PurchaseResult{}, fmt.Errorf("player service is unavailable")
	}
	if catalog == nil {
		return PurchaseResult{}, fmt.Errorf("shop catalog is unavailable")
	}
	if quantity == 0 {
		return PurchaseResult{}, fmt.Errorf("purchase quantity must be positive")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	product, found := catalog.Lookup(commodityID)
	if !found {
		return PurchaseResult{Status: PurchaseUnknownCommodity, Message: "商品不存在或已下架"}, nil
	}
	result := PurchaseResult{Product: product}
	if method != PaymentGameMoney {
		switch method {
		case PaymentQCoin:
			result.Status = PurchaseExternalFunds
			result.Message = "Q币不足"
			if mixed {
				result.Message = "Q币或Q点不足"
			}
		case PaymentQPoint:
			result.Status = PurchaseExternalFunds
			result.Message = "Q点不足"
			if mixed {
				result.Message = "Q点或Q币不足"
			}
		case PaymentKubiGem:
			result.Status = PurchaseExternalFunds
			result.Message = "酷比宝石不足"
		case PaymentVNet:
			result.Status = PurchaseExternalFunds
			result.Message = "该支付方式不可用"
		default:
			result.Status = PurchaseUnsupportedMethod
			result.Message = "未知支付方式"
		}
		return result, nil
	}

	_, cosmetic := service.lookupEquipment(product.ItemID)
	// A multi-unit bubble/appearance pack is a consumable stock item, not a
	// one-piece rental. It may be bought repeatedly and stays permanent.
	nonStackable := product.AvailablePeriod != 0 || (cosmetic && product.Quantity == 1)
	if nonStackable && quantity != 1 {
		return PurchaseResult{}, fmt.Errorf("non-stackable equipment can only be purchased one at a time")
	}
	price := uint64(product.SugarPrice) * uint64(quantity)
	count := uint64(product.Quantity) * uint64(quantity)
	if price > math.MaxUint32 || count > math.MaxUint32 {
		return PurchaseResult{}, fmt.Errorf("purchase total exceeds supported currency or inventory quantity")
	}
	product.SugarPrice = uint32(price)
	product.Quantity = uint32(count)
	var updated game.PlayerProfile
	var err error
	item := game.NewPermanentItemInfo(product.ItemID, product.Quantity)
	if product.AvailablePeriod != 0 {
		item.AvailPeriod = product.AvailablePeriod
	}
	var release func()
	if authorize != nil {
		release, err = authorize()
		if err != nil {
			return PurchaseResult{}, err
		}
		if release == nil {
			return PurchaseResult{}, fmt.Errorf("purchase authorization has no release function")
		}
	}
	func() {
		if release != nil {
			defer release()
		}
		updated, err = service.repository.PurchaseInventoryItem(ctx, uin, item, product.SugarPrice, !nonStackable)
	}()
	if err != nil {
		switch {
		case errors.Is(err, persistence.ErrInsufficientGameMoney):
			// The socket's profile can predate rewards or another purchase.
			// Keep the account lock while obtaining the committed wallet for
			// the rejection, so the client sees the balance used for spending.
			current, loadErr := service.loadLocked(ctx, uin)
			if loadErr != nil {
				return PurchaseResult{}, loadErr
			}
			return PurchaseResult{Status: PurchaseInsufficientFunds, Message: "糖币不足", Product: product,
				Profile: current, BalanceLeft: current.GameInfo.Money}, nil
		case errors.Is(err, persistence.ErrInventoryItemOwned):
			return PurchaseResult{Status: PurchaseAlreadyOwned, Message: "该道具已在背包中", Product: product}, nil
		case errors.Is(err, persistence.ErrInventoryKindLimitReached):
			return PurchaseResult{Status: PurchaseInventoryFull, Message: "背包已满", Product: product}, nil
		default:
			return PurchaseResult{}, err
		}
	}
	updated, err = service.projectEquipmentLocked(ctx, uin, updated)
	if err != nil {
		return PurchaseResult{}, err
	}
	message := "购买成功"
	_, purpleStock := persistence.PurpleStockDays(product.ItemID)
	if _, _, timed := persistence.TimedEffectSpec(product.ItemID); timed || purpleStock {
		message = "购买成功，请在背包使用后开始计时"
	}
	return PurchaseResult{
		Status: PurchaseSuccess, Message: message, Product: product,
		Profile: updated, BalanceLeft: updated.GameInfo.Money,
	}, nil
}

// UpdateItemStatuses applies the confirmed 0x0085 semantics without knowing
// anything about packets or connections. Cosmetics update role loadouts;
// ordinary prepared props update their account inventory status fields.
func (service *PlayerService) UpdateItemStatuses(ctx context.Context, uin uint32, currentRole byte, profile game.PlayerProfile, changes []game.ItemStatusChange) (game.PlayerProfile, error) {
	if uin == 0 {
		return game.PlayerProfile{}, fmt.Errorf("item status update requires a non-zero UIN")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	current, err := service.repository.Load(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, fmt.Errorf("reload item-status-change profile: %w", err)
	}
	updated := cloneProfile(current)
	var equipmentChanges []equipment.Change
	for _, change := range changes {
		if change.ItemID == 0 || change.ItemID > math.MaxUint16 {
			return game.PlayerProfile{}, fmt.Errorf("item-status-change item ID %d is outside inventory range", change.ItemID)
		}
		index := inventoryIndex(updated.Inventory, uint16(change.ItemID))
		if index < 0 || updated.Inventory[index].NumOfItem == 0 {
			return game.PlayerProfile{}, fmt.Errorf("item-status-change item %d is not active", change.ItemID)
		}
		if definition, cosmetic := service.lookupEquipment(updated.Inventory[index].ItemID); cosmetic {
			roleID := change.NewRoleID
			if roleID == 0 {
				roleID = currentRole
			}
			if roleID == 0 {
				return game.PlayerProfile{}, fmt.Errorf("item-status-change equipment item %d has no role", change.ItemID)
			}
			equipmentChanges = append(equipmentChanges, equipment.Change{
				RoleID: roleID, Slot: definition.Slot, ItemID: updated.Inventory[index].ItemID,
				Equipped: change.NewStatus == game.ItemStatusActive,
			})
			// Equipment ownership state and role loadouts are orthogonal. SQLite
			// stores status 2 for the shop's 收藏柜, while status 1 is projected
			// exclusively from player_loadouts. Collecting also unequips the item;
			// restoring changes only the ownership-state flag.
			updated.Inventory[index].ItemStatus = change.NewStatus
			if change.NewStatus == game.ItemStatusActive {
				updated.Inventory[index].ItemStatus = game.ItemStatusAvailable
			}
			updated.Inventory[index].ItemRoleID = 0
			continue
		}
		updated.Inventory[index].ItemStatus = change.NewStatus
		updated.Inventory[index].ItemRoleID = change.NewRoleID
	}
	if err := updated.Validate(); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("validate item-status-change profile: %w", err)
	}
	items := make([]game.ItemInfo, 0, len(changes))
	seen := make(map[uint16]bool, len(changes))
	for _, change := range changes {
		id := uint16(change.ItemID)
		if !seen[id] {
			seen[id] = true
			items = append(items, updated.Inventory[inventoryIndex(updated.Inventory, id)])
		}
	}
	if err := service.repository.SaveItemStatusChanges(ctx, uin, items, equipmentChanges); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("persist item status and equipment changes: %w", err)
	}
	return service.projectEquipmentLocked(ctx, uin, updated)
}

// SetInventoryItem is the shared account-serialization boundary for
// administrative and gameplay inventory replacement.
func (service *PlayerService) SetInventoryItem(ctx context.Context, uin uint32, item game.ItemInfo) error {
	if service == nil || service.repository == nil {
		return fmt.Errorf("player service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.repository.SetInventoryItem(ctx, uin, item)
}

// ApplyEquipmentChanges serializes administrative loadout changes with match
// settlement and every other account mutation for the same UIN.
func (service *PlayerService) ApplyEquipmentChanges(ctx context.Context, uin uint32, changes []equipment.Change) error {
	if service == nil || service.repository == nil {
		return fmt.Errorf("player service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.repository.ApplyEquipmentChanges(ctx, uin, changes)
}

// ConsumePreparedItem performs the client-independent inventory part of using
// a prepared prop. Battle membership and player identity remain world rules
// checked by the caller.
func (service *PlayerService) ConsumePreparedItem(ctx context.Context, uin uint32, roleID byte, profile game.PlayerProfile, itemID uint16) (game.PlayerProfile, game.ItemInfo, error) {
	if uin == 0 || itemID == 0 {
		return game.PlayerProfile{}, game.ItemInfo{}, fmt.Errorf("prepared item use requires a UIN and item ID")
	}
	if _, cosmetic := service.lookupEquipment(itemID); cosmetic {
		return game.PlayerProfile{}, game.ItemInfo{}, fmt.Errorf("prepared-use-prop item %d is cosmetic equipment", itemID)
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	current, err := service.repository.Load(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, game.ItemInfo{}, fmt.Errorf("reload prepared-use-prop profile: %w", err)
	}
	updated := cloneProfile(current)
	index := inventoryIndex(updated.Inventory, itemID)
	if index < 0 {
		return game.PlayerProfile{}, game.ItemInfo{}, fmt.Errorf("prepared-use-prop item %d is not in the inventory", itemID)
	}
	item := updated.Inventory[index]
	if !item.Active() || item.ItemStatus == 0 || (item.ItemRoleID != 0 && item.ItemRoleID != roleID) {
		return game.PlayerProfile{}, game.ItemInfo{}, fmt.Errorf("prepared-use-prop item %d is not active in the selected role slot", itemID)
	}
	if err := updated.SetPermanentInventoryItem(itemID, item.NumOfItem-1); err != nil {
		return game.PlayerProfile{}, game.ItemInfo{}, err
	}
	if err := service.repository.Save(ctx, uin, updated); err != nil {
		return game.PlayerProfile{}, game.ItemInfo{}, fmt.Errorf("persist prepared-use-prop inventory: %w", err)
	}
	// Using a prop also refreshes the live inventory. Keep unrelated worn
	// equipment projected so it remains eligible for this round's reward.
	updated, err = service.projectEquipmentLocked(ctx, uin, updated)
	if err != nil {
		return game.PlayerProfile{}, game.ItemInfo{}, fmt.Errorf("project prepared-use-prop equipment: %w", err)
	}
	item.NumOfItem--
	return updated, item, nil
}

type AdventureSettlement struct {
	AwardMultiplier float64
	Reward          *persistence.AdventureReward
	PetRound        PetRoundSettlement
	Result          game.GameResultCode
	AdventurePoints uint32
	CollectedItems  map[uint32]uint32
	// Contributions carries the frozen end-of-journey tiers of the original
	// party when a live final settlement also finishes departed escrow rows.
	// Row values already present in the durable ledger stay authoritative.
	Contributions map[uint32]adventurereward.ContributionSnapshot
}

type CompetitiveSettlement struct {
	PetRound PetRoundSettlement
	Result   game.GameResultCode
	Points   uint32
	// ScenePoints is the face-value part already included in Points. Match
	// progression bonuses must not multiply these collected points again.
	ScenePoints uint32
	// ExperienceAward pins the trusted non-Boss quota policy used for the
	// displayed award. Nil keeps the existing legacy settlement quota path.
	ExperienceAward   *persistence.CompetitiveExperienceAward
	RankingBasePoints *uint32
	MoneyReward       uint32
	MoneyAward        *persistence.MoneyAward
	CollectedItems    map[uint32]uint32
	// PatternAward credits the client's mode-rank page (包子/比武/英雄).
	// Zero disables the update, which is what non-displayed objectives
	// (treasure/tank base/boss) settle with.
	PatternMode  game.PatternGameMode
	PatternAward uint32
}

type CompetitiveSettlementRequest struct {
	UIN        uint32
	Settlement CompetitiveSettlement
}

type AdventureSettlementRequest struct {
	UIN        uint32
	Settlement AdventureSettlement
}

type SettlementResult struct {
	Profile         game.PlayerProfile
	Progression     game.ProgressionChange
	AdventureReward *persistence.AdventureReward
	// MoneyAwarded is the currency credit accepted by this settlement event.
	// It excludes stale session balances and is zero when a replay is rejected.
	MoneyAwarded uint32
	MoneyCredit  *persistence.MoneyCredit
	// Distinguish a rejected replay from a newly committed zero-point award.
	Replayed bool
	// Excludes the lifetime account cap, which was already applied in projection.
	DailyPointsCapped bool
}

func (service *PlayerService) ApplyCompetitiveSettlement(ctx context.Context, uin uint32, profile game.PlayerProfile, settlement CompetitiveSettlement) (game.PlayerProfile, game.ProgressionChange, error) {
	results, err := service.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{{UIN: uin, Settlement: settlement}})
	if err != nil {
		return game.PlayerProfile{}, game.ProgressionChange{}, err
	}
	result := results[uin]
	return result.Profile, result.Progression, nil
}

// GrantChatIdleReward persists one server-timed chat-room award without
// changing win/loss/draw counters or granting sugar coins.
func (service *PlayerService) GrantChatIdleReward(ctx context.Context, uin, competitivePoints, adventureCourage uint32, baseRankings ...persistence.BaseRankingChange) (game.PlayerProfile, error) {
	if service == nil || service.repository == nil || uin == 0 {
		return game.PlayerProfile{}, fmt.Errorf("chat idle reward service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	if repository, supported := service.repository.(interface {
		ApplyChatIdleReward(context.Context, uint32, uint32, uint32, ...persistence.BaseRankingChange) error
	}); supported {
		if err := repository.ApplyChatIdleReward(ctx, uin, competitivePoints, adventureCourage, baseRankings...); err != nil {
			return game.PlayerProfile{}, err
		}
		// Reload the committed balances and durable worn-item projection before
		// replacing the session, without persisting its inventory snapshot.
		return service.loadLocked(ctx, uin)
	}
	profile, err := service.repository.Load(ctx, uin)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, competitivePoints)
	profile.GameInfo, _ = game.ApplyAdventureExperience(profile.GameInfo, adventureCourage)
	if len(baseRankings) != 0 {
		repository, supported := service.repository.(interface {
			SaveProfilesWithPetGrowth(context.Context, map[uint32]game.PlayerProfile, map[uint32]persistence.PetGrowth, ...map[uint32]persistence.BaseRankingChange) error
		})
		if !supported {
			return game.PlayerProfile{}, fmt.Errorf("repository does not support atomic base ranking rewards")
		}
		err = repository.SaveProfilesWithPetGrowth(ctx, map[uint32]game.PlayerProfile{uin: profile}, nil, map[uint32]persistence.BaseRankingChange{uin: baseRankings[0]})
	} else {
		err = service.repository.Save(ctx, uin, profile)
	}
	if err != nil {
		return game.PlayerProfile{}, err
	}
	// This snapshot replaces the online session too. Rebuild its worn-item
	// view from the durable role loadouts, as match settlement does.
	return service.loadLocked(ctx, uin)
}

// ApplyCompetitiveSettlements commits one room's results in a single
// repository transaction. All affected UIN locks are acquired in stable order
// before any profile is loaded, so another application operation cannot
// observe or persist a half-settled room.
func (service *PlayerService) ApplyCompetitiveSettlements(ctx context.Context, requests []CompetitiveSettlementRequest) (map[uint32]SettlementResult, error) {
	if service == nil || service.repository == nil {
		return nil, fmt.Errorf("player service is unavailable")
	}
	uins, byUIN, err := normalizeCompetitiveSettlementRequests(requests)
	if err != nil {
		return nil, err
	}
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	checked := false
	for _, settlement := range byUIN {
		checked = checked || settlement.ExperienceAward != nil
	}
	for attempt := 0; attempt < 8; attempt++ {
		results, err := service.applyCompetitiveSettlementsLocked(ctx, uins, byUIN, checked)
		var retry *competitiveSettlementRetryError
		if !checked || !errors.As(err, &retry) {
			return results, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("competitive settlement changed during eight attempts: %w", persistence.ErrCompetitiveSettlementStale)
}

type competitiveSettlementRetryError struct {
	error
}

// A stale revision rolls back the entire room. Retry only that pre-commit
// failure, never a successful commit or an error from the post-commit reload.
func (service *PlayerService) applyCompetitiveSettlementsLocked(ctx context.Context, uins []uint32, byUIN map[uint32]CompetitiveSettlement, checked bool) (map[uint32]SettlementResult, error) {
	var err error
	profiles := make(map[uint32]game.PlayerProfile, len(uins))
	results := make(map[uint32]SettlementResult, len(uins))
	baseRankings := make(map[uint32]persistence.BaseRankingChange, len(uins))
	experienceAwards := make(map[uint32]persistence.CompetitiveExperienceAward, len(uins))
	expectedRevisions := make(map[uint32]uint64, len(uins))
	committedExperience := make(map[uint32]uint32, len(uins))
	moneyAwards := make(map[uint32]persistence.MoneyAward)
	committedMoney := make(map[uint32]persistence.MoneyCredit)
	for _, uin := range uins {
		var current game.PlayerProfile
		var loadErr error
		if checked {
			repository, supported := service.repository.(interface {
				LoadCompetitiveSettlementProfile(context.Context, uint32) (game.PlayerProfile, uint64, error)
			})
			if !supported {
				return nil, fmt.Errorf("repository does not support revision-checked competitive settlement")
			}
			current, expectedRevisions[uin], loadErr = repository.LoadCompetitiveSettlementProfile(ctx, uin)
		} else {
			current, loadErr = service.repository.Load(ctx, uin)
		}
		if loadErr != nil {
			if checked && errors.Is(loadErr, persistence.ErrCompetitiveSettlementStale) {
				return nil, &competitiveSettlementRetryError{loadErr}
			}
			return nil, fmt.Errorf("reload competitive settlement profile for UIN %d: %w", uin, loadErr)
		}
		settlement := byUIN[uin]
		if settlement.ExperienceAward != nil {
			experienceAwards[uin] = *settlement.ExperienceAward
		}
		updated, progression, projectErr := ProjectCompetitiveSettlement(service.equipment, current, settlement)
		if projectErr != nil {
			return nil, projectErr
		}
		if settlement.MoneyAward != nil {
			a := *settlement.MoneyAward
			a.Requested = updated.GameInfo.Money - current.GameInfo.Money
			if a.DirectRequested != 0 {
				// Preserve the original total for attribution. The projection may
				// already have hit the wallet cap; the transaction applies it once.
				a.Requested = settlement.MoneyReward
			}
			moneyAwards[uin] = a
		}
		profiles[uin] = updated
		results[uin] = SettlementResult{
			Profile: updated, Progression: progression,
			MoneyAwarded: updated.GameInfo.Money - current.GameInfo.Money,
		}
		base := settlement.Points
		if settlement.RankingBasePoints != nil {
			base = *settlement.RankingBasePoints
		}
		_, baseProgression := game.ApplyCompetitiveExperience(current.GameInfo, base)
		baseRankings[uin] = persistence.BaseRankingChange{Points: int64(baseProgression.AppliedPoints)}
	}
	rounds := make(map[uint32]PetRoundSettlement, len(uins))
	for _, uin := range uins {
		round := byUIN[uin].PetRound
		round.victoryMood = byUIN[uin].Result == game.GameResultWin
		rounds[uin] = round
	}
	if err = service.saveSettlementPetsWithExperienceLocked(ctx, profiles, rounds, baseRankings, experienceAwards, expectedRevisions, committedExperience, moneyAwards, committedMoney); err != nil {
		if checked && errors.Is(err, persistence.ErrCompetitiveSettlementStale) {
			return nil, &competitiveSettlementRetryError{err}
		}
		if !errors.Is(err, persistence.ErrMatchSettlementAlreadyApplied) {
			return nil, fmt.Errorf("persist competitive room settlement: %w", err)
		}
		if replayErr := service.verifyRoomSettlementReplay(ctx, rounds); replayErr != nil {
			return nil, replayErr
		}
		// The event journal rejected the entire replay transaction. Return
		// committed snapshots, never the just-projected duplicate rewards.
		for _, uin := range uins {
			results[uin] = SettlementResult{Replayed: true}
		}
	}
	// Return the committed balance and inventory to the live client.
	// Raw inventory does not
	// carry worn status: restore it from the current loadouts before replacing
	// the session, or equipment bonuses disappear after the first round.
	for _, uin := range uins {
		committed, loadErr := service.loadLocked(ctx, uin)
		if loadErr != nil {
			return nil, fmt.Errorf("reload competitive settlement profile for UIN %d: %w", uin, loadErr)
		}
		result := results[uin]
		result.Profile = committed
		if c, ok := committedMoney[uin]; ok {
			result.MoneyAwarded = c.Awarded
			result.MoneyCredit = &c
		}
		if result.Progression.EarnedPoints != 0 {
			change := &result.Progression
			projectedApplied := change.AppliedPoints
			change.CurrentPoints = int64(committed.GameInfo.Point)
			change.AppliedPoints = 0
			if change.CurrentPoints >= change.PreviousPoints {
				change.AppliedPoints = uint32(min(change.CurrentPoints-change.PreviousPoints, int64(change.EarnedPoints)))
			}
			change.CurrentLevel = committed.GameInfo.Degree
			if applied, exists := committedExperience[uin]; exists {
				// Another independent service may have committed between our
				// transaction and reload. Report only this event's exact delta.
				change.AppliedPoints = applied
				change.CurrentPoints = change.PreviousPoints + int64(applied)
				change.CurrentLevel = game.CompetitiveRankForPoints(uint32(change.CurrentPoints)).Degree
			}
			result.DailyPointsCapped = change.AppliedPoints < projectedApplied
			change.LeveledUp = change.CurrentLevel > change.PreviousLevel
			change.Capped = change.AppliedPoints < change.EarnedPoints
		}
		results[uin] = result
	}
	return results, nil
}

func ProjectCompetitiveSettlement(catalog *equipment.Catalog, profile game.PlayerProfile, settlement CompetitiveSettlement) (game.PlayerProfile, game.ProgressionChange, error) {
	if settlement.PatternAward != 0 {
		if settlement.Result != game.GameResultWin || settlement.PatternAward != 1 ||
			(settlement.PatternMode != game.PatternGameModeBun &&
				settlement.PatternMode != game.PatternGameModeMatch &&
				settlement.PatternMode != game.PatternGameModeSculpture) {
			return game.PlayerProfile{}, game.ProgressionChange{}, fmt.Errorf("mode rank requires one awarded point for a win in bun, match, or hero mode")
		}
	}
	updated := cloneProfile(profile)
	switch settlement.Result {
	case game.GameResultLoss:
		updated.GameInfo.LossNum = saturatingAdd(updated.GameInfo.LossNum, 1)
	case game.GameResultDraw:
		updated.GameInfo.EqualNum = saturatingAdd(updated.GameInfo.EqualNum, 1)
	case game.GameResultWin:
		updated.GameInfo.WinNum = saturatingAdd(updated.GameInfo.WinNum, 1)
	default:
		return game.PlayerProfile{}, game.ProgressionChange{}, fmt.Errorf("unsupported competitive settlement result %d", settlement.Result)
	}
	var progression game.ProgressionChange
	award := CompetitiveProgressionReward(updated.GameInfo.Point, settlement.Points, settlement.ScenePoints)
	updated.GameInfo, progression = game.ApplyCompetitiveExperience(updated.GameInfo, award)
	// GAME_OVER carries no money amount. Only the server's validated match
	// rewards and frozen share of the room's pool feed this credit.
	updated.GameInfo, _ = game.ApplyGameMoneyReward(updated.GameInfo, settlement.MoneyReward)
	if err := addCollectedInventoryItems(&updated, settlement.CollectedItems, catalog); err != nil {
		return game.PlayerProfile{}, game.ProgressionChange{}, fmt.Errorf("apply competitive collected items: %w", err)
	}
	// Per-mode rank progress (the client's mode-rank page). A zero award
	// leaves the stored PATTERN_POINT records untouched.
	if settlement.PatternAward > 0 {
		game.ApplyPatternProgress(&updated, settlement.PatternMode, settlement.PatternAward)
	}
	if err := updated.Validate(); err != nil {
		return game.PlayerProfile{}, game.ProgressionChange{}, fmt.Errorf("validate competitive settlement profile: %w", err)
	}
	return updated, progression, nil
}

func (service *PlayerService) ApplyAdventureSettlement(ctx context.Context, uin uint32, profile game.PlayerProfile, settlement AdventureSettlement) (game.PlayerProfile, game.ProgressionChange, error) {
	results, err := service.ApplyAdventureSettlements(ctx, []AdventureSettlementRequest{{UIN: uin, Settlement: settlement}})
	if err != nil {
		return game.PlayerProfile{}, game.ProgressionChange{}, err
	}
	result := results[uin]
	return result.Profile, result.Progression, nil
}

// ApplyAdventureSettlements is the adventure counterpart to the competitive
// batch operation. Collected materials and courage for every connected room
// participant either commit together or do not commit at all.
func (service *PlayerService) ApplyAdventureSettlements(ctx context.Context, requests []AdventureSettlementRequest) (map[uint32]SettlementResult, error) {
	if service == nil || service.repository == nil {
		return nil, fmt.Errorf("player service is unavailable")
	}
	requests, err := service.expandAdventureFinalSettlement(ctx, requests)
	if err != nil {
		return nil, err
	}
	uins, byUIN, err := normalizeAdventureSettlementRequests(requests)
	if err != nil {
		return nil, err
	}
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	profiles := make(map[uint32]game.PlayerProfile, len(uins))
	currentProfiles := make(map[uint32]game.PlayerProfile, len(uins))
	for _, uin := range uins {
		current, loadErr := service.repository.Load(ctx, uin)
		if loadErr != nil {
			return nil, fmt.Errorf("reload adventure settlement profile for UIN %d: %w", uin, loadErr)
		}
		currentProfiles[uin] = current
	}
	// Prepare every reward before staging points, so a rejected/escrow-only
	// settlement cannot create a point award.
	for _, uin := range uins {
		settlement := byUIN[uin]
		if err = prepareAdventureReward(uin, &settlement, service.gameplayCompatibilityMode); err != nil {
			return nil, err
		}
		byUIN[uin] = settlement
		if settlement.Reward != nil && !settlement.Reward.Final {
			if err = service.rememberDeferredAdventureRequest(AdventureSettlementRequest{UIN: uin, Settlement: settlement}); err != nil {
				return nil, err
			}
		}
	}
	now := time.Now()
	newbieAwards, _, awardErr := newbieAwardTargets(byUIN, currentProfiles, now)
	if awardErr != nil {
		return nil, awardErr
	}
	for index := range newbieAwards {
		newbieAwards[index].RunNonce = service.rewardRunNonce
	}
	if stageErr := service.stageNewbiePointAwards(ctx, newbieAwards); stageErr != nil {
		return nil, stageErr
	}
	results := make(map[uint32]SettlementResult, len(uins))
	baseRankings := make(map[uint32]persistence.BaseRankingChange, len(uins))
	var rewards []persistence.AdventureReward
	moneyAwards := make(map[uint32]persistence.MoneyAward)
	committedMoney := make(map[uint32]persistence.MoneyCredit)
	for _, uin := range uins {
		settlement := byUIN[uin]
		current := currentProfiles[uin]
		updated, progression, projectErr := ProjectAdventureSettlement(service.equipment, current, settlement)
		if projectErr != nil {
			return nil, projectErr
		}
		if reward := settlement.Reward; reward != nil && reward.Final && reward.MoneyAward != nil {
			moneyAwards[uin] = *reward.MoneyAward
		}
		profiles[uin] = updated
		baseRankings[uin] = adventureBaseRankingChange(current.GameInfo, settlement)
		if settlement.Reward != nil {
			if updated.GameInfo.ExtPoint > current.GameInfo.ExtPoint {
				settlement.Reward.AwardedExperience = uint32(updated.GameInfo.ExtPoint - current.GameInfo.ExtPoint)
			}
			if updated.GameInfo.ExtPoint < current.GameInfo.ExtPoint {
				deducted := uint64(current.GameInfo.ExtPoint - updated.GameInfo.ExtPoint)
				if settlement.Reward.CourageMultiplier >= settlement.Reward.ExperienceMultiplier {
					settlement.Reward.DeductedCourage = deducted
				} else {
					settlement.Reward.DeductedExperience = deducted
				}
			}
			rewards = append(rewards, *settlement.Reward)
		}
		results[uin] = SettlementResult{Profile: updated, Progression: progression, AdventureReward: settlement.Reward}
	}
	newbieByUIN := make(map[uint32]persistence.NewbiePointAward, len(newbieAwards))
	for _, award := range newbieAwards {
		newbieByUIN[award.UIN] = award
	}
	rounds := make(map[uint32]PetRoundSettlement, len(uins))
	for _, uin := range uins {
		round := byUIN[uin].PetRound
		settlement := byUIN[uin]
		// Departed-player escrow is not a successful final settlement.
		round.victoryMood = settlement.Result == game.GameResultWin &&
			(settlement.Reward == nil || settlement.Reward.Final)
		if award, ok := newbieByUIN[uin]; ok {
			copy := award
			round.NewbieAward = &copy
		}
		rounds[uin] = round
	}
	if err = service.saveSettlementPetsWithExperienceLocked(ctx, profiles, rounds, baseRankings, nil, nil, nil, moneyAwards, committedMoney, rewards); err != nil {
		var routeErr *persistence.AdventureRewardRouteMismatchError
		if errors.As(err, &routeErr) {
			// A rejected fresh capture must not poison the original party's
			// later retry with a mismatching route. Other captures stay intact.
			service.adventureDeferred.Delete(adventureDeferredKey{gameID: routeErr.GameID, uin: routeErr.UIN})
		}
		if !errors.Is(err, persistence.ErrMatchSettlementAlreadyApplied) {
			return nil, fmt.Errorf("persist adventure room settlement: %w", err)
		}
		if replayErr := service.verifyRoomSettlementReplay(ctx, rounds); replayErr != nil {
			return nil, replayErr
		}
		for _, uin := range uins {
			results[uin] = SettlementResult{}
		}
	}
	if len(newbieAwards) != 0 {
		if awardErr := service.applyNewbiePointAwards(ctx, newbieAwards[0].GameID); awardErr != nil {
			return nil, awardErr
		}
	}
	for _, reward := range rewards {
		service.adventureDeferred.Delete(adventureDeferredKey{gameID: reward.GameID, uin: reward.UIN})
	}
	// Return the committed inventory with its current equipment projection,
	// including when the reward journal rejected a replay. All UIN locks are
	// still held, so rebuilding the loadouts cannot race a shop save here.
	for _, uin := range uins {
		committed, loadErr := service.loadLocked(ctx, uin)
		if loadErr != nil {
			return nil, fmt.Errorf("reload adventure settlement profile for UIN %d: %w", uin, loadErr)
		}
		result := results[uin]
		result.Profile = committed
		if credit, ok := committedMoney[uin]; ok {
			result.MoneyAwarded, result.MoneyCredit = credit.Awarded, &credit
			if result.AdventureReward != nil {
				result.AdventureReward.MoneyCredit = &credit
			}
		}
		results[uin] = result
	}
	return results, nil
}

func normalizeCompetitiveSettlementRequests(requests []CompetitiveSettlementRequest) ([]uint32, map[uint32]CompetitiveSettlement, error) {
	if len(requests) == 0 {
		return nil, nil, fmt.Errorf("competitive room settlement is empty")
	}
	byUIN := make(map[uint32]CompetitiveSettlement, len(requests))
	for _, request := range requests {
		if request.UIN == 0 {
			return nil, nil, fmt.Errorf("competitive room settlement contains zero UIN")
		}
		if _, duplicate := byUIN[request.UIN]; duplicate {
			return nil, nil, fmt.Errorf("competitive room settlement duplicates UIN %d", request.UIN)
		}
		if request.Settlement.ExperienceAward != nil {
			award := *request.Settlement.ExperienceAward
			request.Settlement.ExperienceAward = &award
		}
		byUIN[request.UIN] = request.Settlement
	}
	uins := make([]uint32, 0, len(byUIN))
	for uin := range byUIN {
		uins = append(uins, uin)
	}
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	return uins, byUIN, nil
}

func normalizeAdventureSettlementRequests(requests []AdventureSettlementRequest) ([]uint32, map[uint32]AdventureSettlement, error) {
	if len(requests) == 0 {
		return nil, nil, fmt.Errorf("adventure room settlement is empty")
	}
	byUIN := make(map[uint32]AdventureSettlement, len(requests))
	for _, request := range requests {
		if request.UIN == 0 {
			return nil, nil, fmt.Errorf("adventure room settlement contains zero UIN")
		}
		if _, duplicate := byUIN[request.UIN]; duplicate {
			return nil, nil, fmt.Errorf("adventure room settlement duplicates UIN %d", request.UIN)
		}
		byUIN[request.UIN] = request.Settlement
	}
	uins := make([]uint32, 0, len(byUIN))
	for uin := range byUIN {
		uins = append(uins, uin)
	}
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	return uins, byUIN, nil
}

func ProjectAdventureSettlement(catalog *equipment.Catalog, profile game.PlayerProfile, settlement AdventureSettlement) (game.PlayerProfile, game.ProgressionChange, error) {
	if settlement.Result != game.GameResultLoss && settlement.Result != game.GameResultWin {
		return game.PlayerProfile{}, game.ProgressionChange{}, fmt.Errorf("unsupported adventure settlement result %d", settlement.Result)
	}
	updated := cloneProfile(profile)
	var progression game.ProgressionChange
	if settlement.Reward == nil {
		award := adventureAwardWithoutLedger(settlement.AdventurePoints, settlement.AwardMultiplier)
		updated.GameInfo, progression = game.ApplyAdventureExperience(updated.GameInfo, AdventureProgressionReward(updated.GameInfo.ExtPoint, award))
	} else {
		updated.GameInfo, progression = projectAdventureReward(updated.GameInfo, settlement.Reward)
	}
	if err := addCollectedInventoryItems(&updated, settlement.CollectedItems, catalog); err != nil {
		return game.PlayerProfile{}, game.ProgressionChange{}, err
	}
	if err := updated.Validate(); err != nil {
		return game.PlayerProfile{}, game.ProgressionChange{}, fmt.Errorf("validate adventure settlement profile: %w", err)
	}
	return updated, progression, nil
}

func (service *PlayerService) ListPets(ctx context.Context, uin uint32) ([]game.PetInfo, error) {
	return service.repository.ListPets(ctx, uin)
}

func (service *PlayerService) GrantPet(ctx context.Context, uin, petTypeID uint32, name string) (game.PetInfo, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.repository.GrantPet(ctx, uin, petTypeID, name)
}

func (service *PlayerService) DeletePet(ctx context.Context, uin, petID uint32) (bool, error) {
	release, err := service.ReleasePet(ctx, uin, petID)
	return release.Removed, err
}

func (service *PlayerService) ReleasePet(ctx context.Context, uin, petID uint32) (persistence.PetReleaseResult, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	if _, err := service.flushPetCareLocked(ctx, uin, time.Now()); err != nil {
		return persistence.PetReleaseResult{}, err
	}
	release, err := service.repository.ReleasePet(ctx, uin, petID)
	if release.Removed {
		service.petRounds.Delete(uin)
	}
	return release, err
}

type PetInventoryResult struct {
	Pet               game.PetInfo
	ConsumedItemID    uint16
	RemainingQuantity uint32
}

type AvatarForgeResult struct {
	Plan              craftcatalog.ForgePlan
	Item              game.ItemInfo
	RemainingMaterial uint32
	Profile           game.PlayerProfile
}

type CombineResult struct {
	Recipe  craftcatalog.CombineRecipe
	Items   []game.ItemInfo
	Profile game.PlayerProfile
}

func (service *PlayerService) LearnCombineRecipe(ctx context.Context, uin uint32, catalog *craftcatalog.CombineCatalog, bookItemID uint16) (game.ItemInfo, game.PlayerProfile, error) {
	if service == nil || service.repository == nil || catalog == nil || uin == 0 || bookItemID == 0 {
		return game.ItemInfo{}, game.PlayerProfile{}, fmt.Errorf("learn recipe service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	recipe, found := catalog.LookupBook(bookItemID)
	if !found {
		return game.ItemInfo{}, game.PlayerProfile{}, fmt.Errorf("item %d is not a canonical combine book", bookItemID)
	}
	item, err := service.repository.LearnCombineRecipe(ctx, uin, recipe)
	if err != nil {
		return game.ItemInfo{}, game.PlayerProfile{}, err
	}
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return game.ItemInfo{}, game.PlayerProfile{}, fmt.Errorf("reload learned recipe profile: %w", err)
	}
	return item, profile, nil
}

// ReconcileLearnedRecipes rebuilds the server-side recipe index from the
// canonical client representation: an owned combine book whose ITEM_INFO
// status is ItemStatusLearnedRecipe. RequestLearnScroll reaches the server as
// ITEM_STATUS_CHANGE (0x0085), so this reconciliation belongs on that generic
// status path as well as login migration, not only on the older compatibility
// handler that called LearnCombineRecipe directly.
func (service *PlayerService) ReconcileLearnedRecipes(ctx context.Context, uin uint32, catalog *craftcatalog.CombineCatalog) error {
	if service == nil || service.repository == nil || catalog == nil || uin == 0 {
		return fmt.Errorf("learned recipe reconciliation is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.repository.ReconcileLearnedRecipes(ctx, uin, catalog)
}

// Combine validates the client-provided material identity list against the
// authoritative recipe. Quantities always come from the recovered v110 table.
func (service *PlayerService) Combine(ctx context.Context, uin uint32, catalog *craftcatalog.CombineCatalog, productItemID uint16, requestedMaterialIDs []uint32) (CombineResult, error) {
	if service == nil || service.repository == nil || catalog == nil || uin == 0 || productItemID == 0 {
		return CombineResult{}, fmt.Errorf("combine service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	recipe, found := catalog.Lookup(productItemID)
	if !found {
		return CombineResult{}, fmt.Errorf("combine product %d has no canonical recipe", productItemID)
	}
	if len(requestedMaterialIDs) != len(recipe.Materials) {
		return CombineResult{Recipe: recipe}, fmt.Errorf("combine product %d sent %d materials, want %d", productItemID, len(requestedMaterialIDs), len(recipe.Materials))
	}
	requested := make(map[uint16]int, len(requestedMaterialIDs))
	for _, rawID := range requestedMaterialIDs {
		if rawID == 0 || rawID > math.MaxUint16 {
			return CombineResult{Recipe: recipe}, fmt.Errorf("combine material ID %d is outside inventory range", rawID)
		}
		requested[uint16(rawID)]++
	}
	for _, material := range recipe.Materials {
		if requested[material.ItemID] != 1 {
			return CombineResult{Recipe: recipe}, fmt.Errorf("combine product %d material list does not match recipe", productItemID)
		}
	}
	items, err := service.repository.ApplyCombineRecipe(ctx, uin, recipe)
	if err != nil {
		return CombineResult{Recipe: recipe}, err
	}
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return CombineResult{}, fmt.Errorf("reload combine profile: %w", err)
	}
	return CombineResult{Recipe: recipe, Items: items, Profile: profile}, nil
}

// ForgeAvatar validates the original avatarforge.ini rules before crossing
// the persistence boundary. Color and visual effect remain independent bytes
// throughout the use case and the legacy response.
func (service *PlayerService) ForgeAvatar(ctx context.Context, uin uint32, catalog *craftcatalog.Catalog, operation craftcatalog.ForgeOperation, targetItemID, materialItemID uint16, entropy io.Reader) (AvatarForgeResult, error) {
	if service == nil || service.repository == nil || catalog == nil || uin == 0 {
		return AvatarForgeResult{}, fmt.Errorf("avatar forge service is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	target, found, err := service.repository.InventoryItem(ctx, uin, targetItemID)
	if err != nil {
		return AvatarForgeResult{}, err
	}
	if !found {
		return AvatarForgeResult{}, fmt.Errorf("avatar forge target %d is not owned", targetItemID)
	}
	plan, err := catalog.Plan(operation, target, materialItemID, entropy)
	if err != nil {
		return AvatarForgeResult{Item: target}, err
	}
	item, remaining, err := service.repository.ApplyAvatarForge(ctx, uin, plan)
	if err != nil {
		if item.ItemID == 0 {
			item = target
		}
		return AvatarForgeResult{Plan: plan, Item: item}, err
	}
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return AvatarForgeResult{}, fmt.Errorf("reload avatar forge profile: %w", err)
	}
	return AvatarForgeResult{Plan: plan, Item: item, RemainingMaterial: remaining, Profile: profile}, nil
}

// AdoptPetFromCard keeps account-item identity and owned-pet identity
// separate. CardLink is the audited itemCFG -> PetCfg mapping.
func (service *PlayerService) AdoptPetFromCard(ctx context.Context, uin uint32, link petcatalog.CardLink) (PetInventoryResult, error) {
	if link.ItemID == 0 || link.ItemID > math.MaxUint16 || link.PetTypeID == 0 {
		return PetInventoryResult{}, fmt.Errorf("invalid pet-card mapping item=%d type=%d", link.ItemID, link.PetTypeID)
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	pet, remaining, err := service.repository.AdoptPetFromInventory(ctx, uin, uint16(link.ItemID), link.PetTypeID, link.Name)
	if err != nil {
		return PetInventoryResult{}, err
	}
	return PetInventoryResult{Pet: pet, ConsumedItemID: uint16(link.ItemID), RemainingQuantity: remaining}, nil
}

// LearnPetSkillFromBook persists PetCfg's sparse skill byte in
// PET_BASE_INFO.Skills, using the canonical itemCFG-to-PetCfg name mapping.
// The book's category-local resource ID is artwork metadata, not a skill ID.
func (service *PlayerService) LearnPetSkillFromBook(ctx context.Context, uin, petID uint32, book petcatalog.SkillBookLink) (PetInventoryResult, error) {
	if book.ItemID == 0 || book.ItemID > math.MaxUint16 || book.Skill.SkillID == 0 || book.Skill.Level == 0 || !book.Skill.Learned {
		return PetInventoryResult{}, fmt.Errorf("item %d is not a canonical learned pet skill book", book.ItemID)
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	pet, remaining, err := service.repository.LearnPetSkillFromInventory(
		ctx, uin, petID, uint16(book.ItemID), book.Skill.SkillID, book.Skill.Level,
	)
	if err != nil {
		return PetInventoryResult{}, err
	}
	return PetInventoryResult{Pet: pet, ConsumedItemID: uint16(book.ItemID), RemainingQuantity: remaining}, nil
}

// FeedPet consumes one canonical food item and applies the three original
// pet axes atomically. Incomplete original descriptions are rejected by the
// protocol adapter before reaching this method.
func (service *PlayerService) FeedPet(ctx context.Context, uin, petID uint32, food petcatalog.FoodLink, thresholds []uint32) (PetInventoryResult, error) {
	if food.ItemID == 0 || food.ItemID > math.MaxUint16 || !food.Complete {
		return PetInventoryResult{}, fmt.Errorf("item %d is not pet food with a complete original effect", food.ItemID)
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	if _, err := service.flushPetCareLocked(ctx, uin, time.Now()); err != nil {
		return PetInventoryResult{}, err
	}
	pet, remaining, err := service.repository.FeedPetFromInventory(
		ctx, uin, petID, uint16(food.ItemID), food.Effect, thresholds,
	)
	if err != nil {
		return PetInventoryResult{}, err
	}
	return PetInventoryResult{Pet: pet, ConsumedItemID: uint16(food.ItemID), RemainingQuantity: remaining}, nil
}

func (service *PlayerService) SetPetActive(ctx context.Context, uin, petID uint32, active bool) (game.PetInfo, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	if _, err := service.flushPetCareLocked(ctx, uin, time.Now()); err != nil {
		return game.PetInfo{}, err
	}
	pet, err := service.repository.SetPetActive(ctx, uin, petID, active)
	if err == nil {
		service.petRounds.Delete(uin)
	}
	return pet, err
}

func (service *PlayerService) RenamePet(ctx context.Context, uin, petID uint32, name string) (game.PetInfo, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.repository.RenamePet(ctx, uin, petID, name)
}

func (service *PlayerService) lockPlayer(uin uint32) func() {
	if service == nil {
		return func() {}
	}
	value, _ := service.playerMu.LoadOrStore(uin, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex.Unlock
}

func (service *PlayerService) lookupEquipment(itemID uint16) (equipment.Item, bool) {
	if service == nil || service.equipment == nil {
		return equipment.Item{}, false
	}
	return service.equipment.Lookup(itemID)
}

func cloneProfile(profile game.PlayerProfile) game.PlayerProfile {
	profile.Inventory = append([]game.ItemInfo(nil), profile.Inventory...)
	// PatternPoints shares one backing array on assignment; projection must not
	// alias the source the repository just loaded, so copy it independently.
	profile.PatternPoints = append([]game.PatternPoint(nil), profile.PatternPoints...)
	return profile
}

func inventoryIndex(items []game.ItemInfo, itemID uint16) int {
	for index := range items {
		if items[index].ItemID == itemID {
			return index
		}
	}
	return -1
}

func saturatingAdd(value, increment uint32) uint32 {
	if increment > math.MaxUint32-value {
		return math.MaxUint32
	}
	return value + increment
}
