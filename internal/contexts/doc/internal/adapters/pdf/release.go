package pdf

import (
	"fmt"
	"time"

	app "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/application"
	doc "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
)

// The release instruction (IDP-REL-V1) and the revocation notice (IDP-REL-REVOKE-V1) a destination agent receives
// (V2.154, 验收标准_阶段7_报关与舱单.md 二十 4): the case, the house document's number and version, the authorization's
// terms and, on the notice, the revocation's reason. They print organizations and identifiers only, never a person's
// contact, and only what stays as stored, so that the same sending renders the same bytes.
const (
	TemplateReleaseInstruction = "IDP-REL-V1"
	TemplateReleaseRevocation  = "IDP-REL-REVOKE-V1"
)

var _ app.ReleaseRenderer = Renderer{}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	return t.UTC().Format("2006-01-02 15:04 MST")
}

// RenderRelease renders a sending to the agent.
func (Renderer) RenderRelease(r app.ReleaseRendering) ([]byte, string, error) {
	a, st, c := r.Authorization, r.Case, r.Content
	template, title := TemplateReleaseInstruction, "CARGO RELEASE INSTRUCTION"
	switch r.Kind {
	case doc.SendingInstruction:
	case doc.SendingRevocation:
		if a.Revocation == nil {
			return nil, "", fmt.Errorf("%w: a revocation notice of an authorization not revoked", doc.ErrInvalidRelease)
		}
		template, title = TemplateReleaseRevocation, "REVOCATION OF A CARGO RELEASE"
	default:
		return nil, "", fmt.Errorf("%w: sending kind %q", doc.ErrInvalidRelease, r.Kind)
	}
	page := &Page{}
	const left = 36.0
	top := PageHeight - 40
	line := func(size float64, s string) {
		for _, l := range wrap(s, PageWidth-72, size) {
			page.Text(left, top, size, l)
			top -= size + 5
		}
	}
	line(14, title)
	line(8, "Issued by DOC for the destination agent. A release instruction is not a delivery; a revocation does not undo what the agent did.")
	top -= 6
	line(10, fmt.Sprintf("Release case %s, authorization %d", st.CaseID, a.No))
	line(10, fmt.Sprintf("House document %s %s, version %d (%s)", st.Kind, r.Number, r.Version, c.ReleaseType))
	line(10, "Legal entity: "+st.LegalEntityID)
	line(10, "Destination agent (ORG party): "+a.AgentPartyID)
	line(10, "Released to: "+a.ReleaseTo)
	line(10, "Valid until: "+stamp(a.ValidUntil))
	line(10, "Authorized at "+stamp(a.At)) // no person's account: it may be an e-mail address (the review of V2.154, M1)
	if c.Consignee.LegalName != "" {
		line(9, fmt.Sprintf("Consignee on the document: %s (%s)", c.Consignee.LegalName, c.Consignee.CountryCode))
	}
	if r.Kind == doc.SendingInstruction {
		top -= 6
		line(9, "Release the whole consignment to the party named above against this instruction.")
		if st.ReleaseType == doc.ReleaseOriginals {
			line(9, "The document was issued as originals: release only against one original bill of lading, surrendered to you.")
		}
	} else {
		top -= 6
		line(10, "REVOKED at "+stamp(a.Revocation.At))
		line(10, "Reason: "+a.Revocation.Reason)
		line(9, "Do not release the cargo under this authorization. Report any release already made.")
	}
	return Document(title+" "+st.CaseID, []*Page{page}), template, nil
}
