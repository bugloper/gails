// Package controllers holds the HTTP controllers. Set groups them with their
// dependencies, playing the role of Rails' ApplicationController.
package controllers

import "github.com/gails/gails/examples/todo-api/app/models"

// Set is every controller, wired with its dependencies.
type Set struct {
	Todos TodosController
}

// New builds the controllers.
func New(store *models.Store) *Set {
	return &Set{Todos: TodosController{Store: store}}
}
