package config

import (
	"strings"
	"testing"
)

func TestTelegramModeConfig(t *testing.T) {
	const token = "123456:example-token"
	keys := []string{"CTR_GO_TELEGRAM_BOT_TOKEN", "CTR_GO_ALLOWED_USER_IDS", "CTR_GO_SYNC_GROUP_ID"}
	for mask := 0; mask < 8; mask++ {
		values := []string{token, "42", "-1001"}
		file := map[string]string{}
		for i, key := range keys {
			if mask&(1<<i) != 0 {
				file[key] = values[i]
			}
		}
		cfg := fromSource(envSource{file: file})
		err := cfg.ValidateTelegram()
		if (err == nil) != (mask == 0 || mask == 7) || (err == nil && cfg.TelegramEnabled() != (mask == 7)) {
			t.Fatalf("mask %d: mode=%t err=%v", mask, cfg.TelegramEnabled(), err)
		}
		if err != nil && strings.Contains(err.Error(), token) {
			t.Fatal("validation exposed the token")
		}
	}
	for _, file := range []map[string]string{
		{"CTR_GO_SYNC_GROUP_ID": "invalid"},
		{"CTR_GO_EXTERNAL_REQUESTS_TOPIC_ID": "17"},
		{"CTR_GO_SYNC_INITIAL_TOPIC_LIMIT": "5"},
		{"CTR_GO_TELEGRAM_BOT_TOKEN": "123456:example/path", "CTR_GO_ALLOWED_USER_IDS": "42", "CTR_GO_SYNC_GROUP_ID": "-1001"},
		{"CTR_TELEGRAM_BOT_TOKEN": token, "CTR_ALLOWED_USER_IDS": "42,invalid", "CTR_GO_SYNC_GROUP_ID": "-1001"},
	} {
		if err := fromSource(envSource{file: file}).ValidateTelegram(); err == nil {
			t.Errorf("incomplete or malformed Telegram config was accepted: %v", file)
		}
	}
	cfg := fromSource(envSource{file: map[string]string{
		"CTR_TELEGRAM_BOT_TOKEN": token, "CTR_ALLOWED_USER_IDS": "42", "CTR_GO_SYNC_GROUP_ID": " ",
	}, lookup: func(key string) (string, bool) { return "-1001", key == "CTR_GO_SYNC_GROUP_ID" }})
	if err := cfg.ValidateTelegram(); err != nil || !cfg.TelegramEnabled() {
		t.Fatalf("complete mixed config: %v", err)
	}
}

func TestStandaloneYMessengerRequiresExplicitAuto(t *testing.T) {
	values := map[string]string{
		"CTR_GO_YMESSENGER_ENABLED": "true", "CTR_GO_YMESSENGER_ROBOT_LOGIN": "robot",
		"CTR_GO_YMESSENGER_OAUTH_TEAM_TOKEN": "example-oauth", "CTR_GO_YMESSENGER_ALLOWED_SENDERS": "alice",
	}
	cfg := fromSource(envSource{file: values})
	if err := cfg.ValidateYMessenger(); err == nil || !strings.Contains(err.Error(), "manual approval") {
		t.Fatalf("expected incompatible manual approval: %v", err)
	}
	values["CTR_GO_YMESSENGER_REQUIRE_APPROVAL"] = "false"
	if err := fromSource(envSource{file: values}).ValidateYMessenger(); err != nil {
		t.Fatalf("standalone auto without topic: %v", err)
	}
}
