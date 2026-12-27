package bootstrap

import (
	"os"
	"path/filepath"
	"reflect"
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
	// the default roles printed as a policy file (V2.197, cargo-api -print-policy) are read back as they are
	var printed strings.Builder
	if err = WriteDefaultRolePolicy(&printed); err != nil {
		t.Fatal(err)
	}
	if policy, err = LoadRolePolicy(write("printed.json", printed.String())); err != nil || !reflect.DeepEqual(policy, DefaultRolePolicy()) {
		t.Fatalf("the default roles printed and read back: %v %v", policy, err)
	}
	for name, body := range map[string]string{
		"a malformed permission": `{"roles":{"clerk":["com:read"]}}`,
		"everything":             `{"roles":{"clerk":["*"]}}`,
		"a role without any":     `{"roles":{"clerk":[]}}`,
		"no role":                `{"roles":{}}`,
		"an unknown field":       `{"roles":{"clerk":["com:Read"]},"admins":["x"]}`,
		"a role named oddly":     `{"roles":{"Clerk One":["com:Read"]}}`,
		// V2.167's review, L3: checked as the tokens are at use, of a Cargo context, each role once
		"a one-letter action": `{"roles":{"clerk":["org:A"]}}`,
		"a context too long":  `{"roles":{"clerk":["abcdefghij:Read"]}}`,
		"no such context":     `{"roles":{"clerk":["xyz:Read"]}}`,
		"a role named twice":  `{"roles":{"clerk":["com:Read"],"clerk":["fin:*"]}}`,
		"roles named twice":   `{"roles":{"clerk":["com:Read"]},"roles":{"clerk":["fin:*"]}}`,
		"Roles and roles":     `{"Roles":{"clerk":["com:Read"]},"roles":{"clerk":["fin:*"]}}`,
	} {
		if _, err := LoadRolePolicy(write(strings.ReplaceAll(name, " ", "-")+".json", body)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	// L6: the identity platforms' own role names
	if policy, err = LoadRolePolicy(write("names.json", `{"roles":{"Cargo.Finance":["fin:*"],"cargo_ops":["com:*"]}}`)); err != nil {
		t.Fatal(err)
	}
	if perms, _ = policy.Permissions([]string{"Cargo.Finance", "cargo_ops"}); !slices.Equal(perms, []string{"com:*", "fin:*"}) {
		t.Fatalf("Entra's and Keycloak's role names: %v", perms)
	}
}
