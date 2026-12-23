package kernel

import (
	"regexp"
	"strconv"
)

// The transport document and equipment numbers' check digits (V2.169; 验收标准_阶段9_试点前.md 四 3), one place for every
// context: a container number of ISO 6346 and an air waybill number of IATA's modulus 7.

var (
	containerForm = regexp.MustCompile(`^[A-Z]{3}[UJZ][0-9]{7}$`)
	awbPrefixForm = regexp.MustCompile(`^[0-9]{3}$`)
)

// ValidContainerNumber reports whether a container number is of ISO 6346: an owner code of three letters, the
// equipment category U, J or Z, six digits and the check digit. Each letter stands for a number from 10 to 38 that
// leaves out the multiples of 11; each of the first ten characters is weighted by a power of two, from 1 for the
// first to 512 for the tenth; the check digit is the sum modulo 11, and 0 where that is 10.
func ValidContainerNumber(s string) bool {
	if !containerForm.MatchString(s) {
		return false
	}
	sum := 0
	for i := range 10 {
		v := int(s[i] - '0')
		if i < 4 {
			v = int(s[i]-'A') + 10
			v += (v - 1) / 10 // leaves out 11, 22 and 33
		}
		sum += v << i
	}
	return sum%11%10 == int(s[10]-'0')
}

// ValidMAWB reports whether an air waybill number has the form PPP-SSSSSSSS, the airline's three-digit prefix and
// eight serial digits, the eighth the remainder of the first seven divided by seven.
func ValidMAWB(s string) bool {
	if len(s) != 12 || s[3] != '-' || !awbPrefixForm.MatchString(s[:3]) {
		return false
	}
	for i := 4; i < 12; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	serial, _ := strconv.Atoi(s[4:11])
	return int(s[11]-'0') == serial%7
}
