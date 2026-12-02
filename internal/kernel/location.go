package kernel

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// LocationScheme is the code list a LocationCode comes from.
type LocationScheme string

const (
	// UNLOCODE is UN/ECE Recommendation 16: a two-letter country code and three letters or digits 2 to 9,
	// such as CNSHA for Shanghai.
	UNLOCODE LocationScheme = "UNLOCODE"
	// IATAAirport is a three-letter IATA airport code, such as PVG for Shanghai Pudong.
	IATAAirport LocationScheme = "IATA"
)

// LocationCode is a location in one code list. The scheme is part of the value, so a UN/LOCODE and an
// IATA airport code are never confused. The kernel checks only the form; whether a location exists
// belongs to reference data (MD-26).
type LocationCode struct {
	Scheme LocationScheme
	Code   string
}

// Valid reports whether the code has the form of its scheme.
func (l LocationCode) Valid() bool {
	switch l.Scheme {
	case UNLOCODE:
		if len(l.Code) != 5 || !upper(l.Code[0]) || !upper(l.Code[1]) {
			return false
		}
		for i := 2; i < 5; i++ {
			if !upper(l.Code[i]) && (l.Code[i] < '2' || l.Code[i] > '9') {
				return false
			}
		}
		return true
	case IATAAirport:
		return len(l.Code) == 3 && upper(l.Code[0]) && upper(l.Code[1]) && upper(l.Code[2])
	}
	return false
}

// IsZero reports whether no location is given.
func (l LocationCode) IsZero() bool { return l == LocationCode{} }

func upper(b byte) bool { return b >= 'A' && b <= 'Z' }

// UnmarshalText reads a location as a query parameter gives it (since V2.107): a UN/LOCODE alone ("CNSHA"), or the
// scheme and the code ("IATA:PVG", "UNLOCODE:CNSHA"). Only the form is read; Valid checks it. A JSON body gives the
// object {"scheme", "code"}, which this does not change; there is no MarshalText, so a location's JSON, and a
// command's request hash, are what they were.
func (l *LocationCode) UnmarshalText(b []byte) error {
	s := string(b)
	if scheme, code, ok := strings.Cut(s, ":"); ok {
		*l = LocationCode{Scheme: LocationScheme(scheme), Code: code}
		return nil
	}
	*l = LocationCode{Scheme: UNLOCODE, Code: s}
	return nil
}

// UnmarshalJSON reads a location as its JSON is written, the object of its scheme and code (since V2.114, when a
// one-step operation's recorded command is read back to send it again): only that object, with no other key, so that a
// request body is read as strictly as before. A string is not a location in JSON.
func (l *LocationCode) UnmarshalJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var o struct {
		Scheme LocationScheme
		Code   string
	}
	if err := d.Decode(&o); err != nil {
		return err
	}
	for _, r := range string(o.Scheme) + o.Code {
		if r < 0x20 || r == 0x7f {
			return errors.New("kernel: a location has a control character")
		}
	}
	*l = LocationCode{Scheme: o.Scheme, Code: o.Code}
	return nil
}
