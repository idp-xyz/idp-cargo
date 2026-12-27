package locations

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// archive is a release archive of the files named.
func archive(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		w, err := z.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(files[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// V2.197 (the pilot rehearsal's finding): the UNECE's own archive is read as downloaded: its parts without a header, with
// Function before Status; a part missing, another layout or another encoding is refused, never read shifted or in part.
func TestReadingTheUNECEsArchive(t *testing.T) {
	const one = ",AD,,.ANDORRA,,,,,,,,\n,AD,ALV,Andorra la Vella,Andorra la Vella,,--34-6--,AI,0601,,4230N 00131E,\n+,AD,EAC,Escàs,Escas,04,--3-----,RL,1407,,,\n"
	const two = "X,GA,OLD,Gone,Gone,,1-------,AI,0701,,,\n,GA,LBV,Libreville,Libreville,,1--45---,AI,9601,LBV,,\"a, remark\""
	var report ImportReport
	locs, column, err := parseRelease(archive(t, "release/csv/UNLOCODE CodeListPart2.csv", two, "release/csv/SubdivisionCodes.csv", "AD,02,Canillo,Parish\n",
		"release/csv/UNLOCODE CodeListPart1.csv", "\ufeff"+one), &report)
	if err != nil {
		t.Fatal(err)
	}
	want := []location{{"ADALV", "Andorra la Vella", "AD", "--34-6--", "AI"}, {"ADEAC", "Escàs", "AD", "--3-----", "RL"}, {"GALBV", "Libreville", "GA", "1--45---", "AI"}}
	if len(locs) != len(want) || locs[0] != want[0] || locs[1] != want[1] || locs[2] != want[2] || report.Skipped != 2 {
		t.Errorf("the locations: %+v, %d skipped; want %+v, 2 skipped", locs, report.Skipped, want)
	}
	if len(column) != 1 || column[0] != [2]string{"LBV", "GALBV"} {
		t.Errorf("the IATA column: %v", column)
	}
	for name, tc := range map[string]struct {
		body []byte
		want string
	}{
		"a part missing":         {archive(t, "UNLOCODE CodeListPart1.csv", one, "UNLOCODE CodeListPart3.csv", two), "lacks part 2"},
		"a part named otherwise": {archive(t, "UNLOCODE CodeListPart1.csv", one, "UNLOCODE CodeListPart2.csv", two, "UNLOCODE CodeListPart 3.CSV", two), "not named as one"},
		"a tenth part":           {archive(t, "UNLOCODE CodeListPart1.csv", one, "UNLOCODE CodeListPart2.csv", two, "UNLOCODE CodeListPart10.csv", two), "not named as one"},
		"one part alone":         {archive(t, "UNLOCODE CodeListPart1.csv", one), "in parts"},
		"no list":                {archive(t, "readme.txt", "x"), "in parts"},
		"a part twice":           {archive(t, "a/CodeListPart1.csv", one, "b/CodeListPart1.csv", one), "twice"},
		"another layout":         {archive(t, "CodeListPart1.csv", "AD,ALV,Andorra\n", "CodeListPart2.csv", two), "12 columns"},
		"another encoding":       {archive(t, "CodeListPart1.csv", ",AD,EAC,Esc\xe0s,Escas,04,--3-----,RL,1407,,,\n", "CodeListPart2.csv", two), "UTF-8"},
		"a part without archive": {[]byte(one), "unlocode-latest.zip"},
		"a broken archive":       {[]byte("PK\x03\x04 broken"), "archive"},
	} {
		if _, _, err := parseRelease(tc.body, &ImportReport{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

// V2.197: what is longer than the limit is refused, never cut.
func TestAReleaseIsReadWhole(t *testing.T) {
	if b, err := readWhole(strings.NewReader("12345"), 5); err != nil || string(b) != "12345" {
		t.Errorf("at the limit: %q %v", b, err)
	}
	if _, err := readWhole(strings.NewReader("123456"), 5); err == nil {
		t.Error("longer than the limit: taken")
	}
}
