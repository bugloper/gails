package models

import "github.com/gails/gails/orm"

// Comment is a reader's comment on a post.
type Comment struct {
	orm.Model
	PostID   int64  `json:"post_id"`
	AuthorID int64  `json:"author_id" validate:"required"`
	Body     string `json:"body" validate:"required,max=2000"`
	Author   *User  `json:"author,omitempty" orm:"belongs_to"`
}
