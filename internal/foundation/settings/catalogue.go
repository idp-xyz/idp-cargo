// Package settings is the mechanism by which a context's rules that differ from one customer to another are configured,
// not coded (the design of the configuration of the rules, sections 2, 3 and 6). A context registers its items in a
// Catalogue: each item has values ordered from strict to loose, a default (the "standard" profile's), the scopes it may
// be set at and, for a value that needs one, a parameter. A Ledger holds the change sets proposed, approved and
// cancelled so far and answers what is in force for a scope at a time, which version it is, and whether a change set is
// a loosening and so needs a second person.
//
// The package is pure Go: it keeps no state and runs no SQL. A context supplies its catalogue and stores the ledger's
// rows (FIN's are in migrations/fin/000017_fin_settings.sql). Foundation packages import no other.
package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Scope is a level of the chain at which a value is set: the tenant (the company; its ID is empty) or an entity under
// it, such as a legal entity. Stored rows name a scope by kind and ID only, never by its position in the chain.
type Scope struct {
	Kind string
	ID   string
}

// Kinds of scope. A context may add kinds (a branch, a transport mode) without changing a row already stored: the
// chain of a scope comes from the context's Hierarchy, not from the rows.
const (
	KindTenant      = "TENANT"
	KindLegalEntity = "LEGAL_ENTITY"
)

// TenantScope is the company's scope.
var TenantScope = Scope{Kind: KindTenant}

// Chain is the scopes consulted for one scope, the most specific first and the tenant last.
type Chain []Scope

// Hierarchy answers the chain of a scope, or an error when the scope is not one the context knows.
type Hierarchy func(Scope) (Chain, error)

// Param is the parameter a value asks for, required when the value is chosen: by default an amount in the functional
// currency of the scope it is given at, in minor units, which may be given at the Kinds of scope only, because the same
// number means something else in another currency. LooserWhenHigher says that a higher amount lets more through, so
// raising it is a loosening. Unit names another unit in messages (V2.120, PHY's tolerances: "basis points", "kilograms"),
// and Max bounds it (0: MaxParam); the least is 1 either way. LooserWhenLower says the opposite: a lower figure lets more
// through (V2.145, EVT's lead before a cut-off: a shorter lead warns later), so lowering it loosens.
type Param struct {
	Name             string
	TitleZH, TitleEN string
	Kinds            []string
	LooserWhenHigher bool
	LooserWhenLower  bool
	Unit             string
	Max              int64
}

// unit is the parameter's unit in messages.
func (p *Param) unit() string {
	if p.Unit == "" {
		return "an amount in the functional currency in minor units"
	}
	return p.Unit
}

// max is the parameter's upper bound.
func (p *Param) max() int64 {
	if p.Max == 0 {
		return MaxParam
	}
	return p.Max
}

// MaxParam bounds a parameter in minor units.
const MaxParam int64 = 1_000_000_000_000_000

// Value is one choice of an item, with its identifier and its titles.
type Value struct {
	ID               string
	TitleZH, TitleEN string
	Param            *Param
}

// Item is one setting of a context.
type Item struct {
	Key              string // for example fin.F1
	TitleZH, TitleEN string
	Values           []Value // from strict to loose
	Default          string  // the identifier of the standard profile's value
	// DefaultParam is the default value's parameter, when that value takes one (V2.120): the setting in force where
	// nothing is set carries it.
	DefaultParam *int64
	Kinds        []string
	Control      bool // an internal control
	Explanation  string
}

// Rank is the position of a value among the item's, 0 for the strictest; ok is false for an unknown value.
func (it Item) Rank(value string) (rank int, ok bool) {
	i := slices.IndexFunc(it.Values, func(v Value) bool { return v.ID == value })
	return i, i >= 0
}

// Setting is the value in force for one item in one scope.
type Setting struct {
	Value string
	Param *int64
	From  Scope // the scope the value is set at
	Set   bool  // false when the item's default applies
	// ChangeID is the change set that set the value; Exception says that a scope below the tenant holds a value looser
	// than the tenant's, an approved exception that stays in force when the tenant tightens.
	ChangeID  string
	Exception bool
}

// Config is the settings in force for one scope, by item key.
type Config map[string]Setting

// Rule is a rule across items: it answers an error naming the items and the way out when a configuration breaks it.
type Rule func(Config) error

// Reference is a fact a context keeps with its own history and lists in the catalogue, though the settings commands do
// not change it (the design's E1 to E4): what it governs, where it is changed, and whether a change needs approval.
type Reference struct {
	Key              string
	TitleZH, TitleEN string
	Governs          string
	ChangedBy        string
	Approval         bool
	ApprovalNote     string
}

// Catalogue is a context's items, its cross-item rules and its scope hierarchy; Reference lists the reference data the
// context keeps elsewhere.
type Catalogue struct {
	Context   string
	Items     []Item
	Reference []Reference
	Rules     []Rule
	Hierarchy Hierarchy
}

// Item answers the item with the key.
func (c *Catalogue) Item(key string) (Item, bool) {
	i := slices.IndexFunc(c.Items, func(it Item) bool { return it.Key == key })
	if i < 0 {
		return Item{}, false
	}
	return c.Items[i], true
}

var (
	keyPattern   = regexp.MustCompile(`^[a-z]{2,8}\.[A-Z][A-Za-z0-9]{0,31}$`)
	valuePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
)

// Check answers the first way in which the catalogue itself is wrong: a key or value that is not an identifier, one
// used twice, an item with fewer than two values, a default that is not one of them, no scope to set it at, a title
// missing, a parameter without a scope.
func (c *Catalogue) Check() error {
	if c.Context == "" || c.Hierarchy == nil || len(c.Items) == 0 {
		return errors.New("settings: a catalogue has a context, a hierarchy and items")
	}
	keys := map[string]bool{}
	for _, it := range c.Items {
		switch {
		case !keyPattern.MatchString(it.Key) || keys[it.Key]:
			return fmt.Errorf("settings: item key %q is not an identifier or is used twice", it.Key)
		case it.TitleZH == "" || it.TitleEN == "" || it.Explanation == "":
			return fmt.Errorf("settings: item %s needs its titles and an explanation", it.Key)
		case len(it.Values) < 2 || len(it.Kinds) == 0:
			return fmt.Errorf("settings: item %s needs two values or more and a scope to be set at", it.Key)
		}
		keys[it.Key] = true
		rank, ok := it.Rank(it.Default)
		if !ok {
			return fmt.Errorf("settings: the default of %s is not one of its values", it.Key)
		}
		if p := it.Values[rank].Param; (p != nil) != (it.DefaultParam != nil) || p != nil && (*it.DefaultParam < 1 || *it.DefaultParam > p.max()) {
			return fmt.Errorf("settings: the default of %s has its parameter, within its range, exactly when its value takes one", it.Key)
		}
		seen := map[string]bool{}
		for _, v := range it.Values {
			if !valuePattern.MatchString(v.ID) || seen[v.ID] || v.TitleZH == "" || v.TitleEN == "" {
				return fmt.Errorf("settings: value %q of %s is not an identifier, is used twice or has no titles", v.ID, it.Key)
			}
			seen[v.ID] = true
			if v.Param != nil && (v.Param.Name == "" || len(v.Param.Kinds) == 0 || v.Param.Max < 0 || v.Param.Max > MaxParam) {
				return fmt.Errorf("settings: the parameter of %s %s needs a name, a scope and a range within 1 to %d", it.Key, v.ID, MaxParam)
			}
			if v.Param != nil && v.Param.LooserWhenHigher && v.Param.LooserWhenLower {
				return fmt.Errorf("settings: the parameter of %s %s is looser one way only", it.Key, v.ID)
			}
		}
	}
	return nil
}

// Table renders the catalogue as a Markdown table, one row for each item: its key, titles, values from strict to
// loose with the default in bold, the scopes it may be set at, whether it is an internal control and its explanation.
func (c *Catalogue) Table() string {
	var b strings.Builder
	b.WriteString("| Key | Title | Values, strict to loose (default in bold) | Set at | Internal control | Explanation |\n|---|---|---|---|---|---|\n")
	for _, it := range c.Items {
		var values []string
		for _, v := range it.Values {
			s := v.ID + " (" + v.TitleEN + " / " + v.TitleZH + ")"
			if v.Param != nil {
				s += ", with " + v.Param.Name
			}
			if v.ID == it.Default {
				if it.DefaultParam != nil {
					s += fmt.Sprintf(" = %d", *it.DefaultParam)
				}
				s = "**" + s + "**"
			}
			values = append(values, s)
		}
		control := "no"
		if it.Control {
			control = "yes"
		}
		fmt.Fprintf(&b, "| %s | %s / %s | %s | %s | %s | %s |\n", it.Key, it.TitleEN, it.TitleZH, strings.Join(values, "; "),
			strings.Join(it.Kinds, ", "), control, it.Explanation)
	}
	if len(c.Reference) > 0 {
		b.WriteString("\nReference data, kept in the context's own records and not changed by the settings commands:\n\n" +
			"| Key | Title | Governs | Changed by | Needs approval |\n|---|---|---|---|---|\n")
		for _, r := range c.Reference {
			approval := "no"
			if r.Approval {
				approval = "yes"
			}
			fmt.Fprintf(&b, "| %s | %s / %s | %s | %s | %s: %s |\n", r.Key, r.TitleEN, r.TitleZH, r.Governs, r.ChangedBy, approval, r.ApprovalNote)
		}
	}
	return b.String()
}

// Version names the catalogue's content that a configuration depends on: the context, and each item's key, default,
// scopes, internal control and values in order with their parameters. It is the first 16 hex digits of the SHA-256 of
// that text, so a change to an item, a value, a default or the order of values is a new version and a change of a
// title or an explanation is not. An exported configuration carries it, so that an import can say the two environments
// differ.
func (c *Catalogue) Version() string {
	var b strings.Builder
	b.WriteString(c.Context)
	for _, it := range c.Items {
		fmt.Fprintf(&b, "\nitem %s default=%s kinds=%s control=%t", it.Key, it.Default, strings.Join(it.Kinds, ","), it.Control)
		if it.DefaultParam != nil { // only when set, so that a catalogue without one keeps its version
			fmt.Fprintf(&b, " default_param=%d", *it.DefaultParam)
		}
		for _, v := range it.Values {
			fmt.Fprintf(&b, "\n value %s", v.ID)
			if v.Param != nil {
				fmt.Fprintf(&b, " param=%s kinds=%s looser_when_higher=%t", v.Param.Name, strings.Join(v.Param.Kinds, ","), v.Param.LooserWhenHigher)
				if v.Param.Unit != "" || v.Param.Max != 0 {
					fmt.Fprintf(&b, " unit=%s max=%d", v.Param.Unit, v.Param.Max)
				}
				if v.Param.LooserWhenLower { // only when set, so that the catalogues before V2.145 keep their versions
					b.WriteString(" looser_when_lower=true")
				}
			}
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}
