package http

import (
	"go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

// RegisterDescribed registers RATE's routes the route table describes (V2.181): the quote list, beside the
// hand-written routes Register keeps (Op.Legacy). The read is "rate:Read".
func RegisterDescribed(r *httpapi.Routes, s api.QuoteListQueries) {
	httpapi.Query(r, kinds, httpapi.Op{Method: "GET", Path: "/v1/quotes", Context: "rate", Calls: "ListQuotes",
		Summary: "List the quotes, the newest first, a page at a time (V2.181)"}, s.ListQuotes)
}
