package kernel

import (
	"reflect"
	"testing"
)

// 验收标准_阶段10 二 1 (V2.172): a name, phone and e-mail in the forms every context compares.
func TestPersonalDataIsNormalized(t *testing.T) {
	v := NewPersonalDataValues([]string{"  Zhang   San ", "", " "}, []string{"+86 138-0013-8000", "12"}, []string{" Zhang@Example.COM ", "nobody"})
	want := PersonalDataValues{Names: []string{"zhang san"}, Phones: []string{"8613800138000"}, Emails: []string{"zhang@example.com"}}
	if !reflect.DeepEqual(v, want) || v.Empty() || !NewPersonalDataValues(nil, []string{"1234"}, nil).Empty() {
		t.Fatalf("%+v", v)
	}
}
