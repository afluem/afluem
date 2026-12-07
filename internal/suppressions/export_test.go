package suppressions

import "github.com/afluem/afluem/internal/store"

// NewStore returns a Store over db, for the store conformance suite.
func NewStore(db store.DBTX) Store {
	return Store{q: store.New(db)}
}
