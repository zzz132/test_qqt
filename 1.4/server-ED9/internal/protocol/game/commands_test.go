package game

import "testing"

func TestCommandRegistryHasNoConflictingIDsOrNames(t *testing.T) {
	definitions := CommandDefinitions()
	if len(definitions) == 0 {
		t.Fatal("command registry is empty")
	}
	byID := make(map[Command]CommandDefinition, len(definitions))
	byName := make(map[string]CommandDefinition, len(definitions))
	for _, definition := range definitions {
		if definition.ID == 0 || definition.Name == "" || definition.Family == "" || definition.Direction == 0 {
			t.Fatalf("incomplete command definition: %+v", definition)
		}
		if previous, exists := byID[definition.ID]; exists {
			t.Fatalf("command ID 0x%04X conflicts between %q and %q", definition.ID, previous.Name, definition.Name)
		}
		if previous, exists := byName[definition.Name]; exists {
			t.Fatalf("command name %q is assigned to both 0x%04X and 0x%04X", definition.Name, previous.ID, definition.ID)
		}
		byID[definition.ID] = definition
		byName[definition.Name] = definition
		resolved, ok := LookupCommand(uint16(definition.ID))
		if !ok || resolved != definition {
			t.Fatalf("lookup 0x%04X = %+v, %v; want %+v", definition.ID, resolved, ok, definition)
		}
	}
	if StartGameResponseCommand != StartGameCommand {
		t.Fatalf("start-game response alias = 0x%04X, want request command 0x%04X", StartGameResponseCommand, StartGameCommand)
	}
	if _, ok := LookupCommand(0xFFFF); ok {
		t.Fatal("unregistered command unexpectedly resolved")
	}
}

func TestClientConfirmedModerationIdentifiers(t *testing.T) {
	commands := []struct {
		got  Command
		want Command
	}{
		{GMKickRequestCommand, 0x0321},
		{GMKickNotifyCommand, 0x0322},
		{GMForbiddenRequestCommand, 0x0323},
		{GMForbiddenNotifyCommand, 0x0324},
		{GMDismissGameRequestCommand, 0x0325},
		{GMDismissGameNotifyCommand, 0x0326},
	}
	for _, command := range commands {
		if command.got != command.want {
			t.Fatalf("moderation command = 0x%04X, want 0x%04X", command.got, command.want)
		}
	}

	schemas := []struct {
		got  ModerationSchema
		want ModerationSchema
	}{
		{GMKickRequestSchema, 0x1F42},
		{GMKickResponseSchema, 0x1F43},
		{GMKickNotifySchema, 0x1F44},
		{GMForbiddenRequestSchema, 0x1F45},
		{GMForbiddenResponseSchema, 0x1F46},
		{GMForbiddenNotifySchema, 0x1F47},
		{GMDismissGameRequestSchema, 0x1F48},
		{GMDismissGameResponseSchema, 0x1F49},
		{GMDismissGameNotifySchema, 0x1F4A},
		{ReportCheatSchema, 0x1F54},
		{SetPlayerIdentityRequestSchema, 0x1F55},
		{SetPlayerIdentityResponseSchema, 0x1F56},
	}
	for _, schema := range schemas {
		if schema.got != schema.want {
			t.Fatalf("moderation schema = 0x%04X, want 0x%04X", schema.got, schema.want)
		}
	}
}
