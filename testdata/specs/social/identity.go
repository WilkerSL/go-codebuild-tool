//go:build ignore

package specs

import "github.com/google/uuid"

type IdentityService struct {
	_    struct{} `gen:"database=own"`
	User struct {
		_            struct{}  `gen:"auth=jwt,register"`
		ID           uuid.UUID `gen:"pk,auto"`
		Email        string    `gen:"required,unique,email,max=254,identity"`
		Name         string    `gen:"required,notempty,max=120"`
		PasswordHash string    `gen:"password,min=12"`
	}
}
