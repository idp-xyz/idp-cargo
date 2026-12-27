package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// 验收标准_阶段9 四 1 (V2.169): the import tool's arguments: the file, the edition and the source needed, the date a
// date, the migrator's DSN needed; it reads nothing from the network.
func TestTheImportsArguments(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for name, c := range map[string]struct {
		args []string
		env  map[string]string
		want string
	}{
		"nothing":               {nil, nil, "-unlocode, -edition and -source are needed"},
		"no date":               {[]string{"-unlocode", "x.csv", "-edition", "UNLOCODE-2026-1", "-source", "UNECE"}, nil, "-published"},
		"a bad date":            {[]string{"-unlocode", "x.csv", "-edition", "E", "-source", "S", "-published", "2026-13-01"}, nil, "-published"},
		"no migrator":           {[]string{"-unlocode", "x.csv", "-edition", "E", "-source", "S", "-published", "2026-12-01"}, nil, "IDP_CARGO_MIGRATOR_DSN"},
		"an IATA file alone":    {[]string{"-unlocode", "x.csv", "-edition", "E", "-source", "S", "-published", "2026-12-01", "-iata", "i.csv"}, nil, "go together"},
		"a stray word":          {[]string{"-unlocode", "x.csv", "now"}, nil, "unexpected arguments"},
		"current and an import": {[]string{"-make-current", "E", "-unlocode", "x.csv"}, nil, "-airports alone, not with -unlocode"},
		"current, no migrator":  {[]string{"-make-current", "E", "-airports", "PVG"}, nil, "IDP_CARGO_MIGRATOR_DSN"},
		"an unknown flag":       {[]string{"-url", "https://unece.org"}, nil, "flag provided but not defined"},
	} {
		var out bytes.Buffer
		if err := run(context.Background(), c.args, env(c.env), &out); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
