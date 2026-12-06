package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

func fakeToken(id string) string {
	return base64.RawStdEncoding.EncodeToString([]byte(id)) + ".GAbCdE.secretpartthatdoesnotmatter"
}

func TestApplicationIDFromToken(t *testing.T) {
	id, err := ApplicationIDFromToken(fakeToken("1579226063744143383"))
	if err != nil || id.String() != "1579226063744143383" {
		t.Fatalf("got %v, %v", id, err)
	}
	if _, err = ApplicationIDFromToken("not-a-token"); err == nil {
		t.Fatal("expected an error for a malformed token")
	}
}

func TestDevGuildIDMustNotBeTheApplicationID(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", fakeToken("1579226063744143383"))
	t.Setenv("DEV_GUILD_ID", "1579226063744143383")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "Application ID") {
		t.Fatalf("expected a clear error, got %v", err)
	}

	t.Setenv("DEV_GUILD_ID", "1571871541816336537")
	cfg, err := Load()
	if err != nil || cfg.DevGuildID.String() != "1571871541816336537" {
		t.Fatalf("valid server ID rejected: %v", err)
	}
}

func TestMissingToken(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error without a token")
	}
}
