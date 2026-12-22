package kernel

import "testing"

// 验收标准_阶段9 四 3 (V2.169): the check digits, shared.
func TestTheNumbersCheckDigits(t *testing.T) {
	for s, want := range map[string]bool{
		"CSQU3054383": true, "MSKU9070323": true, "TGHU0000000": false, "CSQU3054384": false, "CSQX3054383": false, "csqu3054383": false, "CSQU305438": false,
	} {
		if ValidContainerNumber(s) != want {
			t.Errorf("container %s: want %v", s, want)
		}
	}
	for s, want := range map[string]bool{
		"160-12345675": true, "020-00000000": true, "160-12345670": false, "16012345675": false, "16A-12345675": false, "160-1234567X": false,
	} {
		if ValidMAWB(s) != want {
			t.Errorf("air waybill %s: want %v", s, want)
		}
	}
}
