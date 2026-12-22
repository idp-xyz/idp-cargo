package pdf

import fpdf "go.idp.xyz/idp-cargo/internal/foundation/pdf"

// DOC's templates draw with the writer of internal/foundation/pdf, which V2.149 moved there unchanged so that CUS uses
// it too; these names keep the templates and their bytes as they were.
const (
	PageWidth  = fpdf.PageWidth
	PageHeight = fpdf.PageHeight
)

// Page is a page's content stream.
type Page = fpdf.Page

func Width(s string, size float64) float64        { return fpdf.Width(s, size) }
func Document(title string, pages []*Page) []byte { return fpdf.Document(title, pages) }
func wrap(s string, width, size float64) []string { return fpdf.Lines(s, width, size) }
func ucs2(s string) string                        { return fpdf.UCS2(s) }
