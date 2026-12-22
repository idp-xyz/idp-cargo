package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Where a value of a declaration comes from (验收标准_阶段7 六 V2.149 1, 九 2).
const (
	SourceCase     = "CASE"     // what the customs case froze (the exporter's code, the broker's code)
	SourceORG      = "ORG"      // a name ORG holds
	SourceCOM      = "COM"      // the order (the Incoterms rule)
	SourceDOC      = "DOC"      // the house document (bill, conveyance, ports, packs, weight, consignee)
	SourceOperator = "OPERATOR" // the operator, from the customer's invoice and packing list
	SourceDefault  = "DEFAULT"  // a default the operator did not change
)

// Field is a header value and where it comes from.
type Field struct {
	Value  string `json:"value"`
	Source string `json:"source,omitempty"`
}

// Header is a declaration's header (出口货物报关单表头), as CUS prepares it for the broker.
type Header struct {
	ExporterCode         Field `json:"exporter_code"`
	ExporterName         Field `json:"exporter_name"`
	ProductionUnitCode   Field `json:"production_unit_code"`
	ProductionUnitName   Field `json:"production_unit_name"`
	DeclaringUnitCode    Field `json:"declaring_unit_code"`
	DeclaringUnitName    Field `json:"declaring_unit_name"`
	OverseasConsignee    Field `json:"overseas_consignee"`
	OverseasConsigneeAEO Field `json:"overseas_consignee_aeo"`
	CustomsOfExit        Field `json:"customs_of_exit"`
	TransportMode        Field `json:"transport_mode"`
	Conveyance           Field `json:"conveyance"`
	Voyage               Field `json:"voyage"`
	BillNumber           Field `json:"bill_number"`
	TradeMode            Field `json:"trade_mode"`
	TradeCountry         Field `json:"trade_country"`
	DestinationCountry   Field `json:"destination_country"`
	PortOfLoading        Field `json:"port_of_loading"`
	PortOfDischarge      Field `json:"port_of_discharge"`
	Packs                Field `json:"packs"`
	PackageType          Field `json:"package_type"`
	GrossKg              Field `json:"gross_kg"`
	NetKg                Field `json:"net_kg"`
	TransactionMode      Field `json:"transaction_mode"`
	Incoterms            Field `json:"incoterms"`
	Currency             Field `json:"currency"`
	TotalAmount          Field `json:"total_amount"`
	Freight              Field `json:"freight"`
	Insurance            Field `json:"insurance"`
	Marks                Field `json:"marks"`
}

// Line is a goods line, as the operator enters it from the customer's invoice and packing list.
type Line struct {
	LineNo        int    `json:"line_no"`
	HSCode        string `json:"hs_code"`
	Name          string `json:"name"`
	Elements      string `json:"elements"` // 申报要素
	Quantity      string `json:"quantity"`
	Unit          string `json:"unit"`
	LegalQuantity string `json:"legal_quantity"`
	LegalUnit     string `json:"legal_unit"`
	Packs         int64  `json:"packs"`
	GrossKg       string `json:"gross_kg"`
	NetKg         string `json:"net_kg"`
	UnitPrice     string `json:"unit_price"`
	Total         string `json:"total"`
	Currency      string `json:"currency"`
	Origin        string `json:"origin"`
	Destination   string `json:"destination"`
	SourceOfGoods string `json:"source_of_goods"` // 境内货源地
}

// DocRef is the house document version a declaration's DOC values come from.
type DocRef struct {
	DocumentID string `json:"document_id"`
	Version    int    `json:"version"`
	SHA256     string `json:"sha256"`
}

// Content is a declaration version's content; its digest is the SHA-256 of its JSON.
type Content struct {
	Header   Header `json:"header"`
	Lines    []Line `json:"lines"`
	Document DocRef `json:"document"`
}

// Digest is the SHA-256 of the content's JSON, as stored.
func (c Content) Digest() string {
	blob, _ := json.Marshal(c)
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:])
}

// Facts are what the case and the other contexts hold for a declaration, read by the platform: the case's frozen codes,
// ORG's names, the house document's values, the order's Incoterms rule.
type Facts struct {
	ExporterCode, ExporterName           string
	DeclaringUnitCode, DeclaringUnitName string
	Mode                                 string // AIR or SEA
	Conveyance, Voyage                   string
	BillNumber                           string
	PortOfLoading, PortOfDischarge       string
	Packs                                int64
	PackageType                          string
	GrossGrams                           int64
	Consignee, ConsigneeAEO              string // "" for a consignee to order
	Incoterms                            string // "" when the order states none
	Document                             DocRef
}

// Input is what the operator gives: the fields only they know, the overrides of fields with a source, and the lines. An
// empty override keeps the source's value.
type Input struct {
	CustomsOfExit, TradeMode, TradeCountry, DestinationCountry string
	NetKg, Currency, TotalAmount, Freight, Insurance, Marks    string
	ProductionUnitCode, ProductionUnitName                     string
	OverseasConsignee, OverseasConsigneeAEO, TransactionMode   string
	PackageType                                                string
	Lines                                                      []Line
}

// BillNumber writes the bill number field of a declaration: master*house at sea, master_house by air (the filling
// rules as remembered, to be checked; 验收标准_阶段7 九 2).
func BillNumber(mode, master, house string) string {
	switch {
	case master == "":
		return house
	case mode == "AIR":
		return master + "_" + house
	}
	return master + "*" + house
}

// TransactionModeOf answers the transaction mode (成交方式) of an Incoterms rule: the filling rules' table as remembered
// (GAC announcement 2019 No. 18, to be checked): EXW; the F group FOB; CFR and CPT C&F; CIF, CIP and the D group CIF.
func TransactionModeOf(incoterms string) string {
	switch incoterms {
	case "EXW":
		return "EXW"
	case "FCA", "FAS", "FOB":
		return "FOB"
	case "CFR", "CPT":
		return "C&F"
	case "CIF", "CIP", "DAT", "DPU", "DAP", "DDP":
		return "CIF"
	}
	return ""
}

func src(value, source string) Field {
	if strings.TrimSpace(value) == "" {
		return Field{}
	}
	return Field{Value: strings.TrimSpace(value), Source: source}
}

// or is the operator's override of a field, else the field.
func or(override string, f Field) Field {
	if v := strings.TrimSpace(override); v != "" {
		return Field{Value: v, Source: SourceOperator}
	}
	return f
}

// Compose builds a version's content from the facts and the operator's input.
func Compose(f Facts, in Input) Content {
	h := Header{
		ExporterCode: src(f.ExporterCode, SourceCase), ExporterName: src(f.ExporterName, SourceORG),
		DeclaringUnitCode: src(f.DeclaringUnitCode, SourceCase), DeclaringUnitName: src(f.DeclaringUnitName, SourceORG),
		CustomsOfExit: src(in.CustomsOfExit, SourceOperator), TransportMode: src(f.Mode, SourceDOC),
		Conveyance: src(f.Conveyance, SourceDOC), Voyage: src(f.Voyage, SourceDOC), BillNumber: src(f.BillNumber, SourceDOC),
		TradeMode: src(in.TradeMode, SourceOperator), TradeCountry: src(strings.ToUpper(in.TradeCountry), SourceOperator),
		DestinationCountry: src(strings.ToUpper(in.DestinationCountry), SourceOperator),
		PortOfLoading:      src(f.PortOfLoading, SourceDOC), PortOfDischarge: src(f.PortOfDischarge, SourceDOC),
		NetKg: src(in.NetKg, SourceOperator), Incoterms: src(f.Incoterms, SourceCOM),
		Currency: src(strings.ToUpper(in.Currency), SourceOperator), TotalAmount: src(in.TotalAmount, SourceOperator),
		Freight: src(in.Freight, SourceOperator), Insurance: src(in.Insurance, SourceOperator),
	}
	if f.Packs > 0 {
		h.Packs = Field{Value: strconv.FormatInt(f.Packs, 10), Source: SourceDOC}
	}
	if f.GrossGrams > 0 {
		h.GrossKg = Field{Value: Kg(f.GrossGrams), Source: SourceDOC}
	}
	h.ProductionUnitCode = or(in.ProductionUnitCode, h.ExporterCode)
	h.ProductionUnitName = or(in.ProductionUnitName, h.ExporterName)
	h.OverseasConsignee = or(in.OverseasConsignee, src(f.Consignee, SourceDOC))
	h.OverseasConsigneeAEO = or(in.OverseasConsigneeAEO, src(f.ConsigneeAEO, SourceDOC))
	h.TransactionMode = or(in.TransactionMode, src(TransactionModeOf(f.Incoterms), SourceCOM))
	h.Marks = or(in.Marks, Field{Value: "N/M", Source: SourceDefault})
	h.PackageType = or(in.PackageType, src(f.PackageType, SourceDOC))
	lines := slices.Clone(in.Lines)
	for i := range lines {
		lines[i].LineNo = i + 1
		l := &lines[i]
		for _, s := range []*string{&l.HSCode, &l.Name, &l.Elements, &l.Quantity, &l.Unit, &l.LegalQuantity, &l.LegalUnit, &l.GrossKg, &l.NetKg,
			&l.UnitPrice, &l.Total, &l.SourceOfGoods} {
			*s = strings.TrimSpace(*s)
		}
		l.Currency, l.Origin, l.Destination = strings.ToUpper(strings.TrimSpace(l.Currency)), strings.ToUpper(strings.TrimSpace(l.Origin)),
			strings.ToUpper(strings.TrimSpace(l.Destination))
	}
	if lines == nil {
		lines = []Line{}
	}
	return Content{Header: h, Lines: lines, Document: f.Document}
}

// InputOf is the operator's part of a content, so that composing it again with fresh facts shows what the facts changed.
func InputOf(c Content) Input {
	h := c.Header
	op := func(f Field) string {
		if f.Source == SourceOperator {
			return f.Value
		}
		return ""
	}
	return Input{CustomsOfExit: op(h.CustomsOfExit), TradeMode: op(h.TradeMode), TradeCountry: op(h.TradeCountry),
		DestinationCountry: op(h.DestinationCountry), NetKg: op(h.NetKg), Currency: op(h.Currency), TotalAmount: op(h.TotalAmount),
		Freight: op(h.Freight), Insurance: op(h.Insurance), Marks: op(h.Marks), ProductionUnitCode: op(h.ProductionUnitCode),
		ProductionUnitName: op(h.ProductionUnitName), OverseasConsignee: op(h.OverseasConsignee), OverseasConsigneeAEO: op(h.OverseasConsigneeAEO),
		TransactionMode: op(h.TransactionMode), PackageType: op(h.PackageType), Lines: slices.Clone(c.Lines)}
}

// Change is a difference between two versions: a header field or a line's field, and its values.
type Change struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// flatten writes a content's values by key: header.<field> (its value and, apart, its source), line.<n>.<field>,
// document.<field>.
func flatten(c Content) map[string]string {
	out := map[string]string{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				walk(prefix+"."+k, e)
			}
		case []any:
			for _, e := range x {
				if m, ok := e.(map[string]any); ok {
					walk(fmt.Sprintf("%s.%v", prefix, m["line_no"]), m)
				}
			}
		case nil:
		default:
			out[strings.TrimPrefix(prefix, ".")] = fmt.Sprint(x)
		}
	}
	blob, _ := json.Marshal(c)
	var m map[string]any
	_ = json.Unmarshal(blob, &m)
	m["line"] = m["lines"]
	delete(m, "lines")
	walk("", m)
	return out
}

// Changes lists what differs from prev to cur, by key, in order.
func Changes(prev, cur Content) []Change {
	a, b := flatten(prev), flatten(cur)
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	var out []Change
	for k := range keys {
		if strings.HasSuffix(k, ".line_no") {
			continue
		}
		if a[k] != b[k] {
			out = append(out, Change{Field: k, From: a[k], To: b[k]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Field < out[j].Field })
	return out
}

var (
	hsCode    = regexp.MustCompile(`^[0-9]{10}$`)
	customs4  = regexp.MustCompile(`^[0-9]{4}$`)
	country   = regexp.MustCompile(`^[A-Z]{2}$`)
	currency  = regexp.MustCompile(`^[A-Z]{3}$`)
	decimalRe = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]+)?$`)
	modes     = []string{"FOB", "CIF", "C&F", "C&I", "EXW"}
)

// decimal reads a non-negative decimal with at most places decimals.
func decimal(s string, places int) (*big.Rat, bool) {
	if !decimalRe.MatchString(s) {
		return nil, false
	}
	if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i-1 > places {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

// Kg writes grams as kilograms with up to three decimals.
func Kg(grams int64) string {
	s := new(big.Rat).SetFrac64(grams, 1000).FloatString(3)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

// Problems lists what keeps a content from being prepared (验收标准_阶段7 六 V2.149 2): required fields, their forms,
// the lines, and the lines' totals against the header. None: it can be prepared.
func Problems(c Content) []string {
	var p []string
	h := c.Header
	need := func(name string, f Field) bool {
		if strings.TrimSpace(f.Value) == "" {
			p = append(p, name+" is missing")
			return false
		}
		return true
	}
	for _, x := range []struct {
		name string
		f    Field
	}{{"exporter_code", h.ExporterCode}, {"exporter_name", h.ExporterName}, {"production_unit_code", h.ProductionUnitCode},
		{"declaring_unit_code", h.DeclaringUnitCode}, {"overseas_consignee", h.OverseasConsignee}, {"transport_mode", h.TransportMode},
		{"conveyance", h.Conveyance}, {"voyage", h.Voyage}, {"bill_number", h.BillNumber}, {"port_of_loading", h.PortOfLoading},
		{"port_of_discharge", h.PortOfDischarge}, {"packs", h.Packs}, {"package_type", h.PackageType}, {"gross_kg", h.GrossKg}} {
		need(x.name, x.f)
	}
	if need("customs_of_exit", h.CustomsOfExit) && !customs4.MatchString(h.CustomsOfExit.Value) {
		p = append(p, "customs_of_exit is a customs district's four digits")
	}
	if need("trade_mode", h.TradeMode) && !customs4.MatchString(h.TradeMode.Value) {
		p = append(p, "trade_mode is four digits")
	}
	for _, x := range []struct {
		name string
		f    Field
	}{{"trade_country", h.TradeCountry}, {"destination_country", h.DestinationCountry}} {
		if need(x.name, x.f) && !country.MatchString(x.f.Value) {
			p = append(p, x.name+" is an ISO 3166 alpha-2 code")
		}
	}
	if need("transaction_mode", h.TransactionMode) && !slices.Contains(modes, h.TransactionMode.Value) {
		p = append(p, "transaction_mode is one of FOB, CIF, C&F, C&I, EXW")
	}
	if need("currency", h.Currency) && !currency.MatchString(h.Currency.Value) {
		p = append(p, "currency is an ISO 4217 code")
	}
	for _, x := range []struct {
		name   string
		f      Field
		places int
	}{{"freight", h.Freight, 2}, {"insurance", h.Insurance, 2}} {
		if x.f.Value != "" {
			if _, ok := decimal(x.f.Value, x.places); !ok {
				p = append(p, x.name+" is an amount with at most 2 decimals")
			}
		}
	}
	if utf8.RuneCountInString(h.Marks.Value) > 400 {
		p = append(p, "marks are at most 400 characters")
	}
	if len(c.Lines) == 0 {
		p = append(p, "a declaration has goods lines")
	}
	sumPacks := int64(0)
	sumGross, sumNet, sumTotal := new(big.Rat), new(big.Rat), new(big.Rat)
	for _, l := range c.Lines {
		at := fmt.Sprintf("line %d: ", l.LineNo)
		if !hsCode.MatchString(l.HSCode) {
			p = append(p, at+"the HS code is 10 digits")
		}
		if l.Name == "" || l.Elements == "" || l.Unit == "" || l.LegalUnit == "" || l.SourceOfGoods == "" {
			p = append(p, at+"the name, declared elements, units and domestic source of goods are given")
		}
		for _, q := range []struct{ name, v string }{{"quantity", l.Quantity}, {"legal quantity", l.LegalQuantity}} {
			if r, ok := decimal(q.v, 5); !ok || r.Sign() <= 0 {
				p = append(p, at+"the "+q.name+" is above zero, with at most 5 decimals")
			}
		}
		gross, okG := decimal(l.GrossKg, 3)
		net, okN := decimal(l.NetKg, 3)
		switch {
		case !okG || !okN || gross.Sign() <= 0 || net.Sign() <= 0:
			p = append(p, at+"the gross and net weights are kilograms above zero, with at most 3 decimals")
		case net.Cmp(gross) > 0:
			p = append(p, at+"the net weight is above the gross weight")
		default:
			sumGross.Add(sumGross, gross)
			sumNet.Add(sumNet, net)
		}
		if l.Packs < 0 {
			p = append(p, at+"the packs are not below zero")
		}
		sumPacks += l.Packs
		if r, ok := decimal(l.UnitPrice, 4); !ok || r.Sign() <= 0 {
			p = append(p, at+"the unit price is above zero, with at most 4 decimals")
		}
		if r, ok := decimal(l.Total, 2); !ok || r.Sign() <= 0 {
			p = append(p, at+"the total is above zero, with at most 2 decimals")
		} else {
			sumTotal.Add(sumTotal, r)
		}
		if l.Currency != h.Currency.Value {
			p = append(p, at+"the currency is the header's")
		}
		if !country.MatchString(l.Origin) || !country.MatchString(l.Destination) {
			p = append(p, at+"the origin and final destination are ISO 3166 alpha-2 codes")
		}
	}
	if packs, err := strconv.ParseInt(h.Packs.Value, 10, 64); err == nil && len(c.Lines) > 0 && packs != sumPacks {
		p = append(p, fmt.Sprintf("the lines' packs (%d) are not the header's (%d)", sumPacks, packs))
	}
	compare := func(name, header string, places int, sum *big.Rat) {
		r, ok := decimal(header, places)
		switch {
		case header == "":
		case !ok || r.Sign() <= 0:
			p = append(p, fmt.Sprintf("%s is above zero, with at most %d decimals", name, places))
		case len(c.Lines) > 0 && r.Cmp(sum) != 0:
			p = append(p, fmt.Sprintf("the lines' %s (%s) is not the header's (%s)", name, sum.FloatString(places), header))
		}
	}
	compare("gross_kg", h.GrossKg.Value, 3, sumGross)
	compare("net_kg", h.NetKg.Value, 3, sumNet)
	if need("net_kg", h.NetKg) {
		if g, okG := decimal(h.GrossKg.Value, 3); okG {
			if n, okN := decimal(h.NetKg.Value, 3); okN && n.Cmp(g) > 0 {
				p = append(p, "the net weight is above the gross weight")
			}
		}
	}
	if need("total_amount", h.TotalAmount) {
		compare("total_amount", h.TotalAmount.Value, 2, sumTotal)
	}
	return p
}
