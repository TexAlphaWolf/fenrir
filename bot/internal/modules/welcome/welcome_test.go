package welcome

import (
	"testing"

	"github.com/disgoorg/disgo/discord"
)

func TestRender(t *testing.T) {
	got := Render("Hi {user} ({username}), welcome to {server}! #{count} {unknown}", Vars{Mention: "<@1>", Name: "Tex", Server: "Pack", Count: 42})
	if got != "Hi <@1> (Tex), welcome to Pack! #42 {unknown}" {
		t.Fatal(got)
	}
}

func TestCanAssign(t *testing.T) {
	const guild = 100
	manage := discord.PermissionManageRoles
	ok := discord.Role{ID: 5, Position: 3}
	cases := []struct {
		role  discord.Role
		top   int
		perms discord.Permissions
		want  string
	}{
		{ok, 10, manage, ""},
		{discord.Role{ID: guild}, 10, manage, "welcome.role_everyone"},
		{discord.Role{ID: 6, Managed: true}, 10, manage, "welcome.role_managed"},
		{ok, 10, 0, "welcome.role_no_permission"},
		{ok, 3, manage, "welcome.role_too_high"},
		{discord.Role{ID: 7, Position: 1, Permissions: discord.PermissionAdministrator}, 10, manage, "welcome.role_admin"},
	}
	for i, c := range cases {
		if got := CanAssign(c.role, guild, c.top, c.perms); got != c.want {
			t.Errorf("case %d: %q want %q", i, got, c.want)
		}
	}
}
