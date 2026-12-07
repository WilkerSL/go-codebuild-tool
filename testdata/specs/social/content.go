//go:build ignore

package specs

import "github.com/google/uuid"

type ContentService struct {
	_       struct{} `gen:"database=shared"`
	Comment struct {
		ID       uuid.UUID  `gen:"pk,auto"`
		AuthorID *uuid.UUID `gen:"rel=belongs_to:User"`
		Body     string     `gen:"required,notempty,max=2000"`
	}
	Post struct {
		ID       uuid.UUID `gen:"pk,auto"`
		AuthorID uuid.UUID `gen:"rel=belongs_to:User"`
		Title    string    `gen:"required,notempty,max=200"`
	}
}
