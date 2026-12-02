package models

import (
	"database/sql"
	"time"

	db "github.com/gails/gails/orm"
)

type Base struct {
	db.Model
	db.SoftDelete
}

type Post struct {
	Base
	UserID    int64
	Title     string `db:"headline"`
	Draft     bool   `db:",default"`
	Summary   sql.NullString
	Published *time.Time
	Meta      db.JSON[map[string]string]
	Secret    string `db:"-"`
	internal  int
	User      *User `orm:"belongs_to"`
	Tags      []Tag `orm:"many_to_many"`
}

type User struct {
	db.Model
	Email string
	Posts []Post `orm:"has_many"`
}

type Tag struct {
	db.UUIDModel
	Name string
}

// PostFilter is not a model: it embeds nothing from orm.
type PostFilter struct {
	Title string
}
