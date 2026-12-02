// Package controllers holds the blog's HTTP controllers.
package controllers

import "github.com/gails/gails/orm"

// Set is every controller, wired with its dependencies.
type Set struct {
	Users    UsersController
	Posts    PostsController
	Comments CommentsController
	Tags     TagsController
}

// New builds the controllers on db.
func New(db *orm.DB) *Set {
	return &Set{
		Users:    UsersController{DB: db},
		Posts:    PostsController{DB: db},
		Comments: CommentsController{DB: db},
		Tags:     TagsController{DB: db},
	}
}
