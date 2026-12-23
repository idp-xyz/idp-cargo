package httpapi

import (
	"reflect"
	"regexp"
	"strings"
)

// Where a command's If-Match comes from (V2.178, 验收标准_阶段11_界面.md 三 9 and 九 9): the revision a command expects
// is the ETag of the GET of the resource it changes. That GET is found by walking up the command's path, segment by
// segment, to the nearest path a GET answers (path parameters compared by position, not by name): POST
// /v1/documents/{document_id}/approve takes the ETag of GET /v1/documents/{document_id}; an address change, of the
// party's address book. The OpenAPI document states it as x-revision-from, so that a client need not know the
// convention the walks follow.

var paramSegment = regexp.MustCompile(`\{[^}]+\}`)

// IfMatch reports whether the route is a command that expects a revision (If-Match "n").
func (op Op) IfMatch() bool {
	return op.command && op.input != nil && shapeOf(op, op.input).revision != nil
}

// ETag reports whether the route is a query whose result carries a revision, answered as ETag.
func (op Op) ETag() bool {
	if op.command || op.result == nil || op.result.Kind() != reflect.Struct {
		return false
	}
	f, ok := op.result.FieldByName("Revision")
	return ok && f.Type.Kind() == reflect.Int64
}

// RevisionFrom answers, for each route of ops that expects a revision ("POST <path>"), the GET whose ETag it takes
// ("GET <path>"); a command whose path leads to no GET is left out.
func RevisionFrom(ops []Op) map[string]string {
	gets := map[string]string{}
	for _, op := range ops {
		if op.Method == "GET" && !op.Legacy {
			gets[paramSegment.ReplaceAllString(op.Path, "{}")] = op.Path
		}
	}
	out := map[string]string{}
	for _, op := range ops {
		if !op.IfMatch() {
			continue
		}
		segs := strings.Split(op.Path, "/")
		for i := len(segs) - 1; i >= 3; i-- { // never above /v1/<collection>
			if get, ok := gets[paramSegment.ReplaceAllString(strings.Join(segs[:i], "/"), "{}")]; ok {
				out[op.Method+" "+op.Path] = "GET " + get
				break
			}
		}
	}
	return out
}
