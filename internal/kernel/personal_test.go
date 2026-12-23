package kernel

import (
	"reflect"
	"testing"
)

// 验收标准_阶段10 二 1 (V2.172): a name, phone and e-mail in the forms every context compares.
func TestPersonalDataIsNormalized(t *testing.T) {
	v := NewPersonalDataValues([]string{"  Zhang   San ", "", " "}, []string{"+86 138-0013-8000", "12"}, []string{" Zhang@Example.COM ", "nobody"})
	want := PersonalDataValues{Names: []string{"zhang san"}, Phones: []string{"8613800138000"}, Emails: []string{"zhang@example.com"}}
	if !reflect.DeepEqual(v, want) || v.Empty() || !NewPersonalDataValues(nil, []string{"123456"}, nil).Empty() {
		t.Fatalf("%+v", v)
	}
}

// 五之一 修正四 (the review's M4, L2): the same number however it is written; names and e-mails in full-width letters or
// with no-break spaces.
func TestPersonalDataMatchesAcrossForms(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"+86 138 0013 8000", "13800138000", true},
		{"0086 138 0013 8000", "138-0013-8000", true},
		{"１３８００１３８０００", "13800138000", true},
		{"021-6234 5678 转 801", "021-62345678", true},
		{"+86 21 6234 5678", "(021) 6234 5678 ext. 12", true},
		{"+49 40 5555 0002", "040 5555 0002", true},
		{"13800138000", "13800138001", false},
		{"13800138000", "1234513800138000", false}, // five digits more is not a country code
	} {
		if got := PhonesMatch(NormalizePhone(c.a), NormalizePhone(c.b)); got != c.same {
			t.Errorf("%q and %q: %v", c.a, c.b, got)
		}
	}
	if NormalizePhone("123 456") != "" || NormalizePhone("x1234567") != "" {
		t.Fatal("under seven digits, or nothing before the extension")
	}
	if NormalizeName("Zhang\u00a0San") != "zhang san" || NormalizeName("ＺＨＡＮＧ\u3000San") != "zhang san" || NormalizeName("ÉMILE") != "émile" {
		t.Fatalf("names: %q %q", NormalizeName("Zhang\u00a0San"), NormalizeName("ＺＨＡＮＧ\u3000San"))
	}
	if NormalizeEmail("\u00a0Ｚhang@Example.com ") != "zhang@example.com" {
		t.Fatalf("e-mail: %q", NormalizeEmail("\u00a0Ｚhang@Example.com "))
	}
}
