package controllers

import (
	"errors"
	"net/http"

	"github.com/gails/gails"
	"github.com/gails/gails/examples/todo-api/app/models"
	"github.com/gails/gails/problem"
)

// TodosController serves /api/v1/todos.
type TodosController struct {
	Store *models.Store
}

// Compile-time checks that the RESTful actions are wired as intended.
var (
	_ gails.Indexer   = TodosController{}
	_ gails.Shower    = TodosController{}
	_ gails.Creator   = TodosController{}
	_ gails.Updater   = TodosController{}
	_ gails.Destroyer = TodosController{}
)

// CreateTodo is the request body for Create.
type CreateTodo struct {
	Title string `json:"title" validate:"required,max=200"`
}

// UpdateTodo is the request body for Update; absent fields are unchanged.
type UpdateTodo struct {
	Title *string `json:"title" validate:"omitempty,min=1,max=200"`
	Done  *bool   `json:"done"`
}

type todoFilter struct {
	Done *bool `query:"done"`
}

// Index lists todos: ?done=true|false, ?sort=-created_at,title, ?page=&per_page=.
func (tc TodosController) Index(c *gails.Context) error {
	page, err := gails.PageFrom(c, 25)
	if err != nil {
		return err
	}
	order, err := gails.SortFrom(c, "id", "title", "created_at")
	if err != nil {
		return err
	}
	filter, err := gails.BindQuery[todoFilter](c)
	if err != nil {
		return err
	}
	q := models.Query{Done: filter.Done, Offset: page.Offset(), Limit: page.Limit()}
	if len(order) > 0 {
		q.OrderBy, q.Desc = order[0].Field, order[0].Desc
	}
	todos, total := tc.Store.List(q)
	return c.JSON(http.StatusOK, gails.Paginate(todos, page, total))
}

// Show returns one todo.
func (tc TodosController) Show(c *gails.Context) error {
	id, err := c.ParamInt("id")
	if err != nil {
		return err
	}
	todo, err := tc.Store.Find(id)
	if err != nil {
		return notFound(err)
	}
	return c.JSON(http.StatusOK, todo)
}

// Create adds a todo.
func (tc TodosController) Create(c *gails.Context) error {
	in, err := gails.Bind[CreateTodo](c)
	if err != nil {
		return err
	}
	todo := tc.Store.Create(in.Title)
	if u, err := c.URL("api_v1_todo", todo.ID); err == nil {
		c.ResponseWriter().Header().Set("Location", u)
	}
	return c.JSON(http.StatusCreated, todo)
}

// Update changes a todo's title or completion.
func (tc TodosController) Update(c *gails.Context) error {
	id, err := c.ParamInt("id")
	if err != nil {
		return err
	}
	in, err := gails.Bind[UpdateTodo](c)
	if err != nil {
		return err
	}
	todo, err := tc.Store.Update(id, func(t *models.Todo) {
		if in.Title != nil {
			t.Title = *in.Title
		}
		if in.Done != nil {
			t.Done = *in.Done
		}
	})
	if err != nil {
		return notFound(err)
	}
	return c.JSON(http.StatusOK, todo)
}

// Destroy deletes a todo.
func (tc TodosController) Destroy(c *gails.Context) error {
	id, err := c.ParamInt("id")
	if err != nil {
		return err
	}
	if err := tc.Store.Delete(id); err != nil {
		return notFound(err)
	}
	return c.NoContent(http.StatusNoContent)
}

func notFound(err error) error {
	if errors.Is(err, models.ErrNotFound) {
		return problem.NotFound(err.Error())
	}
	return err
}
