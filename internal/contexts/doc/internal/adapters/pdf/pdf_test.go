package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	app "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/application"
	doc "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
)

var t0 = time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)

func house(lines int) app.Rendering {
	party := func(id, name, country string) doc.Party {
		return doc.Party{PartyID: id, LegalName: name, EnglishName: "Party " + id, CountryCode: country,
			Address:     &doc.Address{Lines: []string{"1 Road (Building A)"}, City: "City", CountryCode: country},
			Identifiers: []doc.Identifier{{Type: "CN_USCC", Country: "CN", Value: "91310000MA1FL4XQ3X"}}}
	}
	c := doc.Content{Kind: string(doc.KindHAWB), DocumentID: "DOC-H1", Number: "SHA0000001", MAWB: "781-12345675", IssuerCapacity: "CONSOLIDATOR",
		Issuer: doc.Issuer{Name: "上海示例国际货运代理有限公司", Jurisdiction: "CN"}, IssuePlace: doc.Airport{Code: "CNPVG", IATA: "PVG"}, ReleaseType: "CONSIGNEE_NAMED",
		PaymentIndicator: "PREPAID", Source: doc.SourceRef{Contract: "AirDocFacts v1", MovementID: "AM-1", Version: 1},
		Airline: doc.Airline{Designator: "MU", AWBPrefix: "781"}, Origin: doc.Airport{Code: "CNPVG", IATA: "PVG"}, Destination: doc.Airport{Code: "USJFK", IATA: "JFK"},
		Flights: []doc.Flight{{Flight: "MU587", From: doc.Airport{IATA: "PVG"}, To: doc.Airport{IATA: "JFK"}, ETD: t0}},
		Shipper: party("shipper", "上海发货人有限公司", "CN"), Consignee: party("consignee", "Consignee Inc.", "US"),
		Cargo:               doc.Cargo{Pieces: 6, GrossGrams: 318_000, VolumeCm3: 1_000_000, ChargeableGrams: 318_500},
		Security:            doc.Security{Status: "SPX", Screenings: []doc.Screening{{Screener: "PVG", Method: "XRAY", Reference: "AQ-1", ScreenedAt: t0}}},
		HandlingInformation: "Keep dry"}
	for i := range lines {
		c.Cargo.Lines = append(c.Cargo.Lines, doc.CargoLine{Pieces: 6, PackageType: "CT", GoodsDescription: fmt.Sprintf("Cartons of electronics, line %d", i+1)})
	}
	return app.Rendering{Doc: c, Version: 1, SHA256: strings.Repeat("ab", 32), Status: doc.VersionIssued, IssuedAt: t0}
}

// structure checks a PDF the way a reader starts: the header, every object at the offset the xref table gives, startxref
// at the table, and a /Length for each stream that matches its bytes.
func structure(t *testing.T, pdf []byte) (objects int, pages int) {
	t.Helper()
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("header or trailer")
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(pdf)
	if m == nil {
		t.Fatal("no startxref")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	if !bytes.HasPrefix(pdf[xref:], []byte("xref\n0 ")) {
		t.Fatalf("startxref %d does not point at the table", xref)
	}
	table := strings.Split(string(pdf[xref:]), "\n")
	size, _ := strconv.Atoi(strings.Fields(table[1])[1])
	for i := 1; i < size; i++ {
		offset, _ := strconv.Atoi(table[2+i][:10])
		if want := fmt.Sprintf("%d 0 obj\n", i); !bytes.HasPrefix(pdf[offset:], []byte(want)) {
			t.Fatalf("object %d is not at %d", i, offset)
		}
	}
	for _, s := range regexp.MustCompile(`(?s)<< /Length (\d+) >>\nstream\n(.*?)endstream`).FindAllSubmatch(pdf, -1) {
		if n, _ := strconv.Atoi(string(s[1])); n != len(s[2]) {
			t.Fatalf("stream length %d, %d bytes", n, len(s[2]))
		}
	}
	return size - 1, bytes.Count(pdf, []byte("/Type /Page "))
}

// A kind no template renders is refused, and the renderer names the template of each kind it does render.
func TestAKindWithoutATemplateIsRefused(t *testing.T) {
	r := house(1)
	r.Doc.Kind = "MBL"
	if pdf, err := (Renderer{}).Render(r); !errors.Is(err, doc.ErrNoTemplate) || pdf != nil {
		t.Errorf("MBL rendered: %v", err)
	}
	if name, ok := (Renderer{}).Template("MBL"); ok || name != "" {
		t.Errorf("MBL has template %q", name)
	}
	for kind, want := range map[doc.Kind]string{doc.KindHAWB: "IDP-AWB-V1", doc.KindMAWB: "IDP-AWB-V1", doc.KindHBL: "IDP-HBL-V1", doc.KindHouseSeaWaybill: "IDP-HBL-V1"} {
		if name, ok := (Renderer{}).Template(kind); !ok || name != want {
			t.Errorf("%s: template %q, %v; want %s", kind, name, ok, want)
		}
	}
}

func TestHouseWaybillRendersToAValidDeterministicPDF(t *testing.T) {
	r := house(3)
	pdf, err := Renderer{}.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	objects, pages := structure(t, pdf)
	if objects != 9 || pages != 1 {
		t.Fatalf("%d objects, %d pages", objects, pages)
	}
	again, _ := Renderer{}.Render(house(3))
	if !bytes.Equal(pdf, again) {
		t.Fatal("the same version renders to other bytes")
	}
	s := string(pdf)
	for _, want := range []string{"(HOUSE AIR WAYBILL)", "(SHA0000001)", "(Master air waybill 781-12345675)", "(1 Road \\(Building A\\))", "(318)",
		"(318.5)", "(1.000 M3)", "(MU587 PVG-JFK 2026-11-11)", "(Executed on 2026-11-11 at PVG \\(CNPVG\\))", "/BaseFont /STSong-Light-UniGB-UCS2-H",
		"<4E0A6D77793A4F8B56FD96458D278FD04EE3740667099650516C53F8>"} { // 上海示例国际货运代理有限公司 in UCS-2
		if !strings.Contains(s, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(s, "NOT VALID") || strings.Contains(s, "Contacts:") || strings.Contains(s, "CreationDate") {
		t.Fatal("an issued preview without contacts carries no mark, contact or date")
	}
	r.Status, r.IssuedAt = doc.VersionDraft, time.Time{}
	r.Contacts = []app.CopyContact{{Role: "SHIPPER", Name: "张三", Mobile: "+86 138 0000 0000", Email: "zhang@example.cn"}}
	draft, _ := Renderer{}.Render(r)
	structure(t, draft)
	if !strings.Contains(string(draft), "stream\nq 0.85 g BT /F1 40.00 Tf 0.80 0.60 -0.60 0.80") {
		t.Error("the draft mark is drawn first, beneath the text")
	}
	for _, want := range []string{"(DRAFT - NOT VALID)", "(Not issued)", "(Contacts:)", "(SHIPPER: )", "<5F204E09>",
		"(, +86 138 0000 0000, zhang@example.cn)"} {
		if !strings.Contains(string(draft), want) {
			t.Errorf("draft copy missing %s", want)
		}
	}
	long, _ := Renderer{}.Render(house(120))
	if _, pages := structure(t, long); pages < 2 || !strings.Contains(string(long), "(HOUSE AIR WAYBILL SHA0000001 \\(continued\\))") {
		t.Fatalf("120 cargo lines on %d pages", pages)
	}
}

func TestWrapKeepsLinesWithinWidth(t *testing.T) {
	for _, s := range []string{"Cartons of electronics and accessories for retail stores in the United States", "上海示例国际货运代理有限公司上海浦东新区机场物流园区一号仓库"} {
		lines := wrap(s, 120, 8.5)
		if len(lines) < 2 || strings.Join(lines, "") == "" {
			t.Fatalf("%q: %v", s, lines)
		}
		for _, l := range lines {
			if Width(l, 8.5) > 120 && !strings.Contains(strings.TrimSpace(l), " ") && len([]rune(l)) > 1 {
				t.Errorf("%q is %.1f wide", l, Width(l, 8.5))
			}
		}
	}
	if got := runs("Tel 电话 +86"); len(got) != 3 || got[0] != "Tel " || got[1] != "电话" || got[2] != " +86" {
		t.Fatalf("runs %q", got)
	}
}

// Accented Latin letters and typographic punctuation are Helvetica's (WinAnsi), measured with its widths; only the
// rest goes to the CJK font, a full em each; control characters go.
func TestLatinBeyondASCIIIsHelvetica(t *testing.T) {
	p := &Page{}
	p.Text(10, 10, 10, "Société Ölmühle São Paulo – Müller’s €5\ttab\x07 上海")
	ops := p.ops.String()
	for _, want := range []string{`(Soci\351t\351 \326lm\374hle S\343o Paulo \226 M\374ller\222s \2005 tab )`, "<4E0A6D77>"} {
		if !strings.Contains(ops, want) {
			t.Errorf("missing %s in %s", want, ops)
		}
	}
	if strings.Count(ops, "BT ") != 2 || strings.Contains(ops, "<00E9>") || strings.Contains(ops, "\x07") {
		t.Fatalf("one Helvetica run and one CJK run: %s", ops)
	}
	// é is as wide as e in Helvetica; a CJK character a full em
	if Width("é", 10) != Width("e", 10) || Width("上", 10) != 10 || Width("’", 10) != 2.22 {
		t.Fatalf("widths %v %v %v", Width("é", 10), Width("上", 10), Width("’", 10))
	}
	if got := Width("a\U0001F600", 10); got != Width("a?", 10) {
		t.Fatalf("a character beyond the BMP is a '?': %v", got)
	}
	lines := wrap("contact: someone.with.a.very.long.address@example-shipper-domain.cn", 60, 8.5)
	for _, l := range lines {
		if Width(l, 8.5) > 60 {
			t.Errorf("%q is %.1f wide", l, Width(l, 8.5))
		}
	}
	if strings.Join(lines, "") != "contact:someone.with.a.very.long.address@example-shipper-domain.cn" {
		t.Fatalf("a long word is broken, not lost: %q", lines)
	}
}

func TestWeightsRoundHalfUp(t *testing.T) {
	for grams, want := range map[int64]string{1950: "2", 1250: "1.3", 1350: "1.4", 1949: "1.9", 318_000: "318", 318_500: "318.5", 49: "0", 50: "0.1"} {
		if got := kg(grams); got != want {
			t.Errorf("%d g: %s, want %s", grams, got, want)
		}
	}
	for cm3, want := range map[int64]string{1_000_000: "1.000 M3", 1_234_500: "1.235 M3", 999: "0.001 M3", 12_345_678: "12.346 M3"} {
		if got := m3(cm3); got != want {
			t.Errorf("%d cm3: %s, want %s", cm3, got, want)
		}
	}
}

// A party with names in two languages, four address lines and identifiers grows its box instead of running into the
// next one.
func TestBoxesGrowWithTheirText(t *testing.T) {
	r := house(1)
	r.Doc.Shipper.Address.Lines = []string{"Room 1201, Building 3", "No. 88 Airport Logistics Park Road", "Pudong New Area", "Shanghai Free Trade Zone"}
	r.Doc.Shipper.Identifiers = append(r.Doc.Shipper.Identifiers, doc.Identifier{Type: "CN_CUSTOMS", Country: "CN", Value: "3122260000"})
	pdf, err := Renderer{}.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	structure(t, pdf)
	// the consignee's box starts below the shipper's nine lines: 9 x 10.625 + 23 > 96
	if !strings.Contains(string(pdf), "(Consignee's name and address)") || strings.Contains(string(pdf), "1 0 0 1 40.00 670.00 Tm (Consignee's") {
		t.Fatal("the consignee's box did not move down")
	}
	short, _ := Renderer{}.Render(house(1))
	if !strings.Contains(string(short), "1 0 0 1 40.00 670.00 Tm (Consignee's") {
		t.Fatalf("a short shipper keeps the 96-point box")
	}
}

// A header box with more lines than the page has room for continues after the cargo: nothing is drawn off the page
// or over the execution box, and nothing is lost.
func TestLongHeaderBoxesContinueAfterTheCargo(t *testing.T) {
	r := house(2)
	for i := range 70 {
		r.Doc.Security.Screenings = append(r.Doc.Security.Screenings, doc.Screening{Screener: "PVG", Method: "XRAY", Reference: fmt.Sprintf("AQ-%03d", i),
			ScreenedAt: t0})
	}
	r.Doc.HandlingInformation = strings.Repeat("Keep dry and away from heat, stow upright, do not stack more than two high. ", 12)
	pdf, err := Renderer{}.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	_, pages := structure(t, pdf)
	s := string(pdf)
	for i := range 70 {
		if !strings.Contains(s, fmt.Sprintf("AQ-%03d", i)) {
			t.Fatalf("screening AQ-%03d lost", i)
		}
	}
	if pages < 2 || !strings.Contains(s, "(Security status \\(continued\\):)") || !strings.Contains(s, "(Handling information \\(continued\\):)") ||
		!strings.Contains(s, "\\(continued after the cargo\\)") {
		t.Fatalf("%d pages, continuation missing", pages)
	}
	// every text sits on the page
	for _, m := range regexp.MustCompile(` (-?[0-9.]+) (-?[0-9.]+) Tm `).FindAllStringSubmatch(s, -1) {
		if y, _ := strconv.ParseFloat(m[2], 64); y < 20 || y > PageHeight {
			t.Fatalf("text at y %v", y)
		}
	}
}

// The air waybill's bytes are pinned. A dispatch records the SHA-256 of its copy and GetDispatchCopy renders again and
// compares, so one byte changed in this layout would make every copy recorded since V2.38 answer DOC_COPY_CHANGED. A
// change of layout is a new template; these digests are never edited.
func TestAirWaybillBytesAreUnchanged(t *testing.T) {
	draft := house(3)
	draft.Status, draft.IssuedAt = doc.VersionDraft, time.Time{}
	master := house(3)
	master.Doc.Kind, master.Doc.Number, master.Doc.MAWB = string(doc.KindMAWB), "781-12345675", ""
	master.Doc.IssuerCapacity = doc.KindMAWB.Capacity()
	master.Doc.Cargo.Lines = nil
	for i := range 3 {
		master.Doc.Cargo.Lines = append(master.Doc.Cargo.Lines, doc.CargoLine{HAWB: fmt.Sprintf("SHA000000%d", i+1), Pieces: 2, GrossGrams: 106_000,
			GoodsDescription: fmt.Sprintf("Cartons of electronics, house %d", i+1)})
	}
	copied := house(3)
	copied.Contacts = []app.CopyContact{{Role: "SHIPPER", Name: "张三", Mobile: "+86 138 0000 0000", Email: "zhang@example.cn"},
		{Role: "CONSIGNEE", Name: "Jane Doe", Phone: "+1 212 555 0100"}}
	notified := house(3)
	notified.Doc.IssuerCapacity = "AGENT_OF_CARRIER"
	notified.Doc.Notify = &doc.Party{PartyID: "notify", LegalName: "Notify Ltd.", CountryCode: "GB", Address: &doc.Address{Lines: []string{"2 Street"}, City: "London",
		Postcode: "E1 6AN", CountryCode: "GB"}, Identifiers: []doc.Identifier{{Type: "EORI", Country: "GB", None: true}}}
	long := house(2)
	for i := range 70 {
		long.Doc.Security.Screenings = append(long.Doc.Security.Screenings, doc.Screening{Screener: "PVG", Method: "XRAY", Reference: fmt.Sprintf("AQ-%03d", i),
			ScreenedAt: t0})
	}
	long.Doc.HandlingInformation = strings.Repeat("Keep dry and away from heat, stow upright, do not stack more than two high. ", 12)
	for _, c := range []struct {
		name string
		in   app.Rendering
		want string
	}{
		{"HAWB issued, 3 lines", house(3), "fdda20ba5a10784f5baf8c5fef51113b966d4d5892c717a585d6cad12cf3f618"},
		{"HAWB draft, 3 lines", draft, "c1f2a67e4f406afbd3e99e1b1d4df0b39293908291df35eb8ead38df4ef8b65d"},
		{"HAWB issued, 120 lines", house(120), "81119ecd46602bbf063c084530aee5baabb3f03d302ec2aa2f4e5137b8815078"},
		{"MAWB issued, 3 houses", master, "569e11a19649c6feda509814714bd471ce0f97d0f6ed25a53b63900fc5a2dc53"},
		{"HAWB issued with two contacts", copied, "9d2d6f6d2872925de988240e46c551924912c391c636d40e79a0710234808e4e"},
		{"HAWB issued with an agent of the carrier and a notify party", notified, "cb03beb4106e23ef284dfcfd95eed5b564615b41a54354517c9c263ba450be37"},
		{"HAWB issued with header boxes continued after the cargo", long, "b4a6c021ea0868a2a4d2f1ff6fd0f7463d28961400694512928c65657f4f95b0"},
	} {
		pdf, err := Renderer{}.Render(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := doc.Digest(pdf); got != c.want {
			t.Errorf("%s: SHA-256 %s, pinned %q", c.name, got, c.want)
		}
	}
}

// V2.129, V2.130 (验收标准 八.6c): a master lists its ULDs with their tare and the gross weighed with them, apart from
// its gross weight, which is the cargo's, and the cargo of each routing; a master with neither keeps its bytes.
func TestAMasterListsItsULDsAndTheCargoOfEachRouting(t *testing.T) {
	r := house(0)
	r.Doc.Kind, r.Doc.Number, r.Doc.MAWB = string(doc.KindMAWB), "781-12345675", ""
	r.Doc.Cargo = doc.Cargo{Pieces: 18, GrossGrams: 1_200_000, VolumeCm3: 6_000_000, ChargeableGrams: 1_400_000, Lines: []doc.CargoLine{
		{HAWB: "SHA0000001", Pieces: 10, GrossGrams: 700_000, GoodsDescription: "PARTS"}, {HAWB: "SHA0000002", Pieces: 8, GrossGrams: 500_000,
			GoodsDescription: "PARTS"}}}
	before, err := Renderer{}.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	r.Doc.ULDs = []doc.ULD{{Number: "PMC12345MU", Type: "PMC", TareGrams: 110_000, GrossGrams: 1_120_000, Pieces: 14, Houses: []string{"SHA0000001",
		"SHA0000002"}}}
	r.Doc.FlightParts = []doc.FlightPart{
		{Flights: []doc.Flight{{Flight: "MU587", From: doc.Airport{IATA: "PVG"}, To: doc.Airport{IATA: "JFK"}, ETD: t0}}, Houses: []string{"SHA0000001"},
			Pieces: 10, GrossGrams: 700_000, VolumeCm3: 3_000_000},
		{Flights: []doc.Flight{{Flight: "MU5041", From: doc.Airport{IATA: "PVG"}, To: doc.Airport{IATA: "JFK"}, ETD: t0.Add(24 * time.Hour)}},
			Houses: []string{"SHA0000002"}, Pieces: 8, GrossGrams: 500_000, VolumeCm3: 3_000_000}}
	pdf, err := Renderer{}.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	structure(t, pdf)
	s := string(pdf)
	for _, want := range []string{"(1200)", "(ULD PMC12345MU PMC  tare 110 kg  gross 1120 kg  SLAC 14 pcs  HAWB SHA0000001, SHA0000002)", "SHIPPER'S LOAD AND COUNT \\(SLAC\\)",
		"(MU587 PVG-JFK 2026-11-11: 10 pcs  700 kg  3.000 M3  HAWB SHA0000001)", "(MU5041 PVG-JFK 2026-11-12: 8 pcs  500 kg  3.000 M3  HAWB SHA0000002)"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s", want)
		}
	}
	r.Doc.ULDs, r.Doc.FlightParts = nil, nil
	if again, _ := (Renderer{}).Render(r); !bytes.Equal(before, again) {
		t.Fatal("a master with no ULD and one routing renders to other bytes")
	}
}
