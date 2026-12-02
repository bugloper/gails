package controllers

import (
	"net/http"

	"github.com/gails/gails"
	"github.com/gails/gails/examples/blog-api/app/models"
	"github.com/gails/gails/orm"
)

// UsersController serves /api/v1/users.
type UsersController struct{ DB *orm.DB }

var (
	_ gails.Indexer   = UsersController{}
	_ gails.Shower    = UsersController{}
	_ gails.Creator   = UsersController{}
	_ gails.Updater   = UsersController{}
	_ gails.Destroyer = UsersController{}
)

// UserParams is the body of Create and Update.
type UserParams struct {
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

// Index lists users: ?sort=name,-created_at and ?page=&per_page=.
func (uc UsersController) Index(c *gails.Context) error {
	page, err := gails.PageFrom(c, 25)
	if err != nil {
		return err
	}
	sort, err := gails.SortFrom(c, "name", "email", "created_at")
	if err != nil {
		return err
	}
	q := orm.Query[models.User](uc.DB)
	total, err := q.Count(c)
	if err != nil {
		return err
	}
	for _, s := range sort {
		q = q.Order(order(s, map[string]orm.Order[models.User]{
			"name": models.UserCols.Name.Asc(), "-name": models.UserCols.Name.Desc(),
			"email": models.UserCols.Email.Asc(), "-email": models.UserCols.Email.Desc(),
			"created_at": models.UserCols.CreatedAt.Asc(), "-created_at": models.UserCols.CreatedAt.Desc(),
		}))
	}
	users, err := q.Order(models.UserCols.ID.Asc()).Limit(page.Limit()).Offset(page.Offset()).All(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, gails.Paginate(users, page, total))
}

// Show returns a user.
func (uc UsersController) Show(c *gails.Context) error {
	u, err := orm.Query[models.User](uc.DB).Find(c, c.Param("id"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, u)
}

// Create adds a user.
func (uc UsersController) Create(c *gails.Context) error {
	in, err := gails.Bind[UserParams](c)
	if err != nil {
		return err
	}
	var u models.User
	in.apply(&u)
	if err := orm.Create(c, uc.DB, &u); err != nil {
		return err
	}
	if loc, err := c.URL("api_v1_user", u.ID); err == nil {
		c.ResponseWriter().Header().Set("Location", loc)
	}
	return c.JSON(http.StatusCreated, u)
}

// Update changes the fields present in the body.
func (uc UsersController) Update(c *gails.Context) error {
	in, err := gails.Bind[UserParams](c)
	if err != nil {
		return err
	}
	u, err := orm.Query[models.User](uc.DB).Find(c, c.Param("id"))
	if err != nil {
		return err
	}
	in.apply(&u)
	if err := orm.Update(c, uc.DB, &u); err != nil {
		return err
	}
	return c.JSON(http.StatusOK, u)
}

// Destroy deletes a user with their posts and comments.
func (uc UsersController) Destroy(c *gails.Context) error {
	u, err := orm.Query[models.User](uc.DB).Find(c, c.Param("id"))
	if err != nil {
		return err
	}
	if err := orm.Delete(c, uc.DB, &u); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (in UserParams) apply(u *models.User) {
	if in.Name != nil {
		u.Name = *in.Name
	}
	if in.Email != nil {
		u.Email = *in.Email
	}
}

// order maps a validated sort field to an ORDER BY term.
func order[T any](s gails.SortField, terms map[string]orm.Order[T]) orm.Order[T] {
	key := s.Field
	if s.Desc {
		key = "-" + key
	}
	return terms[key]
}
