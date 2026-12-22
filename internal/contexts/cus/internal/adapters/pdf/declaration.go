// Package pdf renders a declaration version as the declaration data PDF CUS hands to the case's broker (V2.149): the
// header with each value's source, and the goods lines, on A4 pages, with the shared writer of internal/foundation/pdf.
// The same version gives the same bytes. It is data for the broker to declare from, never a customs declaration.
package pdf

import (
	"fmt"
	"strings"

	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
	fpdf "go.idp.xyz/idp-cargo/internal/foundation/pdf"
)

// Template is the template's name, recorded with a rendering.
const Template = "IDP-CUS-DECL-V1"

const (
	margin  = 36.0
	size    = 8.5
	leading = size * 1.35
	footerY = 24.0
)

// Renderer renders declaration versions.
type Renderer struct{}

// sources names a value's source, as the PDF shows it.
var sources = map[string]string{cus.SourceCase: "报关案", cus.SourceORG: "组织", cus.SourceCOM: "订单", cus.SourceDOC: "分单", cus.SourceOperator: "录入",
	cus.SourceDefault: "默认"}

// Render renders version no of the declaration.
func (Renderer) Render(d cus.DeclarationState, no int) ([]byte, string, error) {
	if no < 1 || no > len(d.Versions) {
		return nil, "", fmt.Errorf("cus: declaration %s has no version %d", d.DeclarationID, no)
	}
	v := d.Versions[no-1]
	r := &renderer{title: fmt.Sprintf("Declaration %s version %d", d.DeclarationID, v.No)}
	r.page()
	r.line(13, "出口货物报关单数据（供报关行申报用）")
	r.line(9, "EXPORT DECLARATION DATA — FOR THE CUSTOMS BROKER TO DECLARE FROM; NOT A CUSTOMS DECLARATION")
	r.gap()
	// only what a prepared version froze is printed, so that its PDF stays the same bytes once a later version supersedes
	// it; a draft says it is one
	r.line(size, fmt.Sprintf("报关单 Declaration %s  第 %d 版 Version %d", d.DeclarationID, v.No, v.No))
	if v.Status == cus.VersionDraft {
		r.line(size, "草稿，未定稿，内容还会变 DRAFT — NOT PREPARED; IT MAY STILL CHANGE")
	}
	r.line(size, fmt.Sprintf("报关案 Case %s  货票 Shipment %s", d.CaseID, d.ShipmentID))
	if v.SHA256 != "" {
		r.line(size, "内容摘要 Content SHA-256 "+v.SHA256)
	}
	if v.Reason != "" {
		r.wrap("修改原因 Reason: " + v.Reason)
	}
	if v.Content.Document.DocumentID != "" {
		r.line(size, fmt.Sprintf("分单 House document %s 第 %d 版", v.Content.Document.DocumentID, v.Content.Document.Version))
	}
	r.gap()
	r.heading("表头 Header（括号内为来源）")
	h := v.Content.Header
	for _, f := range []struct {
		label string
		f     cus.Field
	}{
		{"境内发货人编码 Exporter code", h.ExporterCode}, {"境内发货人 Exporter", h.ExporterName},
		{"生产销售单位编码 Production/sales unit code", h.ProductionUnitCode}, {"生产销售单位 Production/sales unit", h.ProductionUnitName},
		{"申报单位编码 Declaring unit code", h.DeclaringUnitCode}, {"申报单位 Declaring unit", h.DeclaringUnitName},
		{"境外收货人 Overseas consignee", h.OverseasConsignee}, {"境外收货人 AEO 编码", h.OverseasConsigneeAEO},
		{"出境关别 Customs of exit", h.CustomsOfExit}, {"运输方式 Transport mode", h.TransportMode},
		{"运输工具名称 Conveyance", h.Conveyance}, {"航次号 Voyage / flight", h.Voyage}, {"提运单号 Bill number", h.BillNumber},
		{"监管方式 Trade mode", h.TradeMode}, {"贸易国 Trade country", h.TradeCountry}, {"运抵国 Destination country", h.DestinationCountry},
		{"装货港 Port of loading", h.PortOfLoading}, {"指运港 Port of discharge", h.PortOfDischarge},
		{"件数 Packs", h.Packs}, {"包装种类 Package type", h.PackageType}, {"毛重 Gross weight (kg)", h.GrossKg}, {"净重 Net weight (kg)", h.NetKg},
		{"成交方式 Transaction mode", h.TransactionMode}, {"贸易条款 Incoterms", h.Incoterms}, {"币制 Currency", h.Currency},
		{"总价 Total amount", h.TotalAmount}, {"运费 Freight", h.Freight}, {"保费 Insurance", h.Insurance}, {"唛头 Marks", h.Marks},
	} {
		value := f.f.Value
		if value == "" {
			value = "—"
		}
		if s := sources[f.f.Source]; s != "" {
			value += "（" + s + "）"
		}
		r.pair(f.label, value)
	}
	r.gap()
	r.heading(fmt.Sprintf("商品 Goods (%d 行 lines)", len(v.Content.Lines)))
	for _, l := range v.Content.Lines {
		r.need(4 * leading)
		r.line(size, fmt.Sprintf("%d  %s  %s", l.LineNo, l.HSCode, l.Name))
		r.wrap("    申报要素 Elements: " + l.Elements)
		r.wrap(fmt.Sprintf("    数量 %s %s；法定数量 %s %s；件数 %d；毛重 %s kg；净重 %s kg", l.Quantity, l.Unit, l.LegalQuantity, l.LegalUnit, l.Packs, l.GrossKg, l.NetKg))
		r.wrap(fmt.Sprintf("    单价 %s；总价 %s %s；原产国 %s；最终目的国 %s；境内货源地 %s", l.UnitPrice, l.Total, l.Currency, l.Origin, l.Destination, l.SourceOfGoods))
	}
	return fpdf.Document(r.title, r.pages), Template, nil
}

// renderer lays text out from the top of a page down, starting a page when the next text does not fit above the footer.
type renderer struct {
	title string
	pages []*fpdf.Page
	y     float64
}

func (r *renderer) page() {
	p := &fpdf.Page{}
	n := len(r.pages) + 1
	p.Text(margin, footerY, 7, fmt.Sprintf("%s · 供报关行申报用，不是报关单 · Not a customs declaration · %s · 第 %d 页 page %d", r.title, Template, n, n))
	r.pages = append(r.pages, p)
	r.y = fpdf.PageHeight - margin
}

func (r *renderer) need(h float64) {
	if r.y-h < footerY+leading {
		r.page()
	}
}

func (r *renderer) line(s float64, text string) {
	r.need(s * 1.35)
	r.y -= s * 1.35
	r.pages[len(r.pages)-1].Text(margin, r.y, s, text)
}

func (r *renderer) wrap(text string) {
	for _, l := range fpdf.Lines(text, fpdf.PageWidth-2*margin, size) {
		r.line(size, l)
	}
}

func (r *renderer) heading(text string) {
	r.need(2 * leading)
	r.line(10, text)
}

func (r *renderer) gap() { r.y -= leading / 2 }

// pair writes a label and its value: the value at a fixed column, wrapped within the page.
func (r *renderer) pair(label, value string) {
	const column = 230.0
	lines := fpdf.Lines(strings.TrimSpace(value), fpdf.PageWidth-margin-column, size)
	r.need(float64(len(lines)) * leading)
	for i, l := range lines {
		r.y -= leading
		p := r.pages[len(r.pages)-1]
		if i == 0 {
			p.Text(margin, r.y, size, label)
		}
		p.Text(column, r.y, size, l)
	}
}
