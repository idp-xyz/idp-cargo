package bootstrap

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 验收标准_阶段9 二 3 (V2.167): the roles' permissions from the platform's roles or a policy file, checked when read; a
// role the policy does not know gives none.
func TestTheRolePolicy(t *testing.T) {
	perms, unknown := DefaultRolePolicy().Permissions([]string{"finance", "auditor"})
	if !slices.Contains(perms, "fin:*") || !slices.Equal(unknown, []string{"auditor"}) {
		t.Fatalf("the platform's roles: %v %v", perms, unknown)
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	policy, err := LoadRolePolicy(write("ok.json", `{"roles":{"cargo-clerk":["com:Read","ful:*"],"cargo-boss":["fin:ApproveSettings"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if perms, unknown = policy.Permissions([]string{"cargo-clerk", "ops"}); !slices.Equal(perms, []string{"com:Read", "ful:*"}) || !slices.Equal(unknown, []string{"ops"}) {
		t.Fatalf("a policy file's roles: %v %v", perms, unknown)
	}
	for name, body := range map[string]string{
		"a malformed permission": `{"roles":{"clerk":["com:read"]}}`,
		"everything":             `{"roles":{"clerk":["*"]}}`,
		"a role without any":     `{"roles":{"clerk":[]}}`,
		"no role":                `{"roles":{}}`,
		"an unknown field":       `{"roles":{"clerk":["com:Read"]},"admins":["x"]}`,
		"a role named oddly":     `{"roles":{"Clerk One":["com:Read"]}}`,
	} {
		if _, err := LoadRolePolicy(write(strings.ReplaceAll(name, " ", "-")+".json", body)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
