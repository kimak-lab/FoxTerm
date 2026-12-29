package signer

import "encoding/json"

func second[T any](_ T, err error) error { return err }

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b[1 : len(b)-1]
}
