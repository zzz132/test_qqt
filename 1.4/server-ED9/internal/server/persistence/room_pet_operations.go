package persistence

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
)

const roomPetOperationsSchema = `CREATE TABLE IF NOT EXISTS room_pet_operations (
	uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
	token TEXT NOT NULL CHECK(length(token)=32),
	room_id INTEGER NOT NULL CHECK(room_id BETWEEN 1 AND 65535),
	event_id INTEGER NOT NULL CHECK(event_id IN (1,6,7)),
	pet_id INTEGER NOT NULL CHECK(pet_id BETWEEN 0 AND 4294967295),
	item_id INTEGER NOT NULL CHECK(item_id BETWEEN 1 AND 65535),
	status INTEGER NOT NULL CHECK(status IN (0,1)),
	reason TEXT NOT NULL,
	created_utc TEXT NOT NULL,
	PRIMARY KEY(uin,token)
)`

var ErrRoomPetOperationConflict = errors.New("room pet token is already bound to different arguments")

// RoomPetOperation is an immutable consumed-item receipt, independent of the
// connection and room lifecycle. Status 0 committed; 1 definitely did not
// consume (including a cancel tombstone). Cache-refresh failures are not
// persisted as failures of the already committed mutation.
type RoomPetOperation struct {
	UIN     uint32
	Token   string
	RoomID  uint16
	EventID game.PetEventID
	PetID   uint32
	ItemID  uint16
	Status  uint16
	Reason  string
}

type RoomPetMutation struct {
	Operation  RoomPetOperation
	Reject     string // Nonempty records a refusal/cancellation without item use.
	Food       petcatalog.FoodEffect
	Thresholds []uint32
	SkillID    byte
	SkillLevel byte
	PetTypeID  uint32
	PetName    string
}

func ValidRoomPetToken(token string) bool {
	if len(token) != 32 || token != strings.ToLower(token) {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}

func (operation RoomPetOperation) valid() bool {
	return operation.UIN != 0 && ValidRoomPetToken(operation.Token) && operation.RoomID != 0 && operation.ItemID != 0 &&
		(operation.EventID == game.PetEventFeed && operation.PetID != 0 ||
			operation.EventID == game.PetEventLearnSkill && operation.PetID != 0 || operation.EventID == game.PetEventAdopt)
}

func (operation RoomPetOperation) sameArguments(other RoomPetOperation) bool {
	return operation.UIN == other.UIN && operation.Token == other.Token && operation.RoomID == other.RoomID &&
		operation.EventID == other.EventID && operation.PetID == other.PetID && operation.ItemID == other.ItemID
}

type roomPetRowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readRoomPetOperation(ctx context.Context, reader roomPetRowReader, uin uint32, token string) (RoomPetOperation, bool, error) {
	operation := RoomPetOperation{UIN: uin, Token: token}
	err := reader.QueryRowContext(ctx, `SELECT room_id,event_id,pet_id,item_id,status,reason FROM room_pet_operations WHERE uin=? AND token=?`, uin, token).
		Scan(&operation.RoomID, &operation.EventID, &operation.PetID, &operation.ItemID, &operation.Status, &operation.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return RoomPetOperation{}, false, nil
	}
	return operation, err == nil, err
}

// RoomPetOperation only reads the journal: unknown status never creates an
// operation, consumes an item, or advances care clocks.
func (store *PlayerStore) RoomPetOperation(ctx context.Context, uin uint32, token string) (RoomPetOperation, bool, error) {
	if store == nil || store.db == nil || uin == 0 || !ValidRoomPetToken(token) {
		return RoomPetOperation{}, false, fmt.Errorf("room pet receipt requires an account and valid token")
	}
	return readRoomPetOperation(ctx, store.db, uin, token)
}

// ApplyRoomPetOperation commits the item mutation and immutable token together.
// A failed mutation is rolled back to a savepoint before its refusal is saved.
// Replaying a token, reconnecting, or reopening SQLite cannot consume again.
func (store *PlayerStore) ApplyRoomPetOperation(ctx context.Context, mutation RoomPetMutation) (RoomPetOperation, error) {
	operation := mutation.Operation
	if store == nil || store.db == nil || !operation.valid() {
		return RoomPetOperation{}, fmt.Errorf("invalid room pet operation")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return RoomPetOperation{}, err
	}
	defer tx.Rollback()
	existing, found, err := readRoomPetOperation(ctx, tx, operation.UIN, operation.Token)
	if err != nil {
		return RoomPetOperation{}, err
	}
	if found {
		if !existing.sameArguments(operation) {
			return RoomPetOperation{}, ErrRoomPetOperationConflict
		}
		return existing, nil
	}
	operation.Status, operation.Reason = 1, mutation.Reject
	if mutation.Reject == "" {
		if _, err = tx.ExecContext(ctx, "SAVEPOINT room_pet_item"); err != nil {
			return RoomPetOperation{}, err
		}
		switch operation.EventID {
		case game.PetEventFeed:
			if mutation.Food == (petcatalog.FoodEffect{}) {
				err = fmt.Errorf("pet food effect is unavailable")
			} else {
				_, _, err = feedPetFromInventoryTx(ctx, tx, operation.UIN, operation.PetID, operation.ItemID, mutation.Food, mutation.Thresholds)
			}
		case game.PetEventLearnSkill:
			_, _, err = learnPetSkillFromInventoryTx(ctx, tx, operation.UIN, operation.PetID, operation.ItemID, mutation.SkillID, mutation.SkillLevel)
		case game.PetEventAdopt:
			if mutation.PetTypeID == 0 {
				err = fmt.Errorf("pet card type is unavailable")
			} else {
				_, _, err = adoptPetFromInventoryTx(ctx, tx, operation.UIN, operation.ItemID, mutation.PetTypeID, mutation.PetName)
			}
		}
		if err != nil {
			operation.Reason = err.Error()
			if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO room_pet_item"); rollbackErr != nil {
				return RoomPetOperation{}, fmt.Errorf("rollback rejected room pet use: %w", rollbackErr)
			}
		} else {
			operation.Status = 0
		}
		if _, err = tx.ExecContext(ctx, "RELEASE room_pet_item"); err != nil {
			return RoomPetOperation{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO room_pet_operations(uin,token,room_id,event_id,pet_id,item_id,status,reason,created_utc) VALUES(?,?,?,?,?,?,?,?,?)`,
		operation.UIN, operation.Token, operation.RoomID, operation.EventID, operation.PetID, operation.ItemID,
		operation.Status, operation.Reason, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return RoomPetOperation{}, err
	}
	if err = tx.Commit(); err != nil {
		return RoomPetOperation{}, err
	}
	return operation, nil
}
