package shape

import (
	"errors"
	"io"
)

// ReadGraphQL keeps only the data envelope from successful responses. Reject
// the whole batch on partial failure rather than infer removals from errors.
func (n *Node) ReadGraphQL(r io.Reader, mode Mode) error {
	var envelopeErr error
	err := Read(r, mode, func(v any) {
		if envelopeErr != nil {
			return
		}
		resp, ok := v.(map[string]any)
		if !ok {
			envelopeErr = errors.New("expected a GraphQL response object")
			return
		}
		if raw, present := resp["errors"]; present {
			list, ok := raw.([]any)
			if !ok || len(list) != 0 {
				envelopeErr = errors.New("GraphQL errors or partial response; compare separately without --graphql")
				return
			}
		}
		if _, ok := resp["data"].(map[string]any); !ok {
			envelopeErr = errors.New("expected a non-null GraphQL data object")
			return
		}
		n.Observe(map[string]any{"data": resp["data"]}, "__typename")
	})
	if err != nil {
		return err
	}
	return envelopeErr
}
