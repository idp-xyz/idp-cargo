// Package paging collects a page of rows whose filter the database only narrows and the domain decides (V2.192).
package paging

// Collect answers at most limit rows, in the order next names them, after the row after ("" for the first page). Next
// answers at most the number of ids it is asked for, after the one given; read answers an id's row and whether the page
// keeps it. The id of the last row comes with the rows when a further one follows.
func Collect[T any](after string, limit int, next func(after string, limit int) ([]string, error), read func(id string) (row T, keep bool, err error)) ([]T, string, error) {
	out, last := []T{}, ""
	for {
		ids, err := next(after, limit+1)
		if err != nil {
			return nil, "", err
		}
		for _, id := range ids {
			row, keep, err := read(id)
			switch {
			case err != nil:
				return nil, "", err
			case !keep:
				continue
			case len(out) == limit:
				return out, last, nil
			}
			out, last = append(out, row), id
		}
		if len(ids) <= limit {
			return out, "", nil
		}
		after = ids[len(ids)-1]
	}
}
