package pdf

import (
	"fmt"
	"strconv"

	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
	fpdf "go.idp.xyz/idp-cargo/internal/foundation/pdf"
)

// ManifestTemplate is the house manifest data PDF's template (V2.152, the thirty-fourth decision 2): DOC's house
// document data as the transmitter keys it, never a filing with customs. A version prepared prints only what it froze.
const ManifestTemplate = "IDP-CUS-HM-V1"

// RenderManifest renders version no of a house manifest.
func (Renderer) RenderManifest(m cus.ManifestState, no int) ([]byte, string, error) {
	if no < 1 || no > len(m.Versions) {
		return nil, "", fmt.Errorf("cus: house manifest %s has no version %d", m.ManifestID, no)
	}
	v := m.Versions[no-1]
	c := v.Content
	r := &renderer{title: fmt.Sprintf("House manifest %s version %d", m.ManifestID, v.No)}
	r.page()
	r.line(13, "分舱单数据（供舱单传输人传输用）")
	r.line(9, "HOUSE MANIFEST DATA — FOR THE MANIFEST TRANSMITTER TO TRANSMIT; NOT A FILING WITH CUSTOMS")
	r.gap()
	purpose := "报送 File"
	if v.Purpose == cus.PurposeDelete {
		purpose = "删除申请 Deletion"
	}
	r.line(size, fmt.Sprintf("分舱单 House manifest %s  第 %d 版 Version %d  %s", m.ManifestID, v.No, v.No, purpose))
	if v.Status == cus.VersionDraft {
		r.line(size, "草稿，未定稿，内容还会变 DRAFT — NOT PREPARED; IT MAY STILL CHANGE")
	}
	if v.SHA256 != "" {
		r.line(size, "内容摘要 Content SHA-256 "+v.SHA256)
	}
	if v.Reason != "" {
		r.wrap("原因 Reason: " + v.Reason)
	}
	if v.Change != nil {
		r.wrap("变更申请 Change application (Order 172 art. 31): " + v.Change.Situation + "；凭证 " + v.Change.EvidenceRef)
	}
	r.line(size, fmt.Sprintf("分单 House document %s 第 %d 版", c.Document.DocumentID, c.Document.Version))
	r.gap()
	party := func(label string, p cus.ManifestParty) {
		if p.ToOrder != "" {
			r.pair(label, "凭指示 "+p.ToOrder)
			return
		}
		r.pair(label, p.Name)
		r.pair("  地址 Address", dash(p.Address)+"  "+p.Country)
		r.pair("  企业代码 Code", dash(p.Code))
		if p.Phone != "" {
			r.pair("  单位电话 Phone", p.Phone)
		}
	}
	r.pair("运输方式 Mode", c.Mode)
	r.pair("分单号 House bill", c.HouseNumber)
	r.pair("主单号 Master bill", c.MasterNumber)
	r.pair("运输工具 Conveyance", c.Conveyance+" "+c.Voyage)
	r.pair("装货港 Port of loading", c.PortOfLoading)
	r.pair("卸货港 Port of discharge", c.PortOfDischarge)
	party("发货人 Shipper", c.Shipper)
	party("收货人 Consignee", c.Consignee)
	if c.Notify != nil {
		party("通知方 Notify", *c.Notify)
	}
	r.pair("件数 Packs", strconv.FormatInt(c.Packs, 10)+" "+c.PackageType)
	r.pair("毛重 Gross weight (kg)", cus.Kg(c.GrossGrams))
	r.pair("品名 Description", c.Description)
	return fpdf.Document(r.title, r.pages), ManifestTemplate, nil
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
