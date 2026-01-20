package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type BlogHandler struct {
	blogService *services.BlogService
}

func NewBlogHandler(bs *services.BlogService) *BlogHandler {
	return &BlogHandler{
		blogService: bs,
	}
}

// ListBlogs returns a list of blog posts
// GET /api/v1/blogs
func (h *BlogHandler) ListBlogs(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	// Default to only published unless user is admin
	onlyPublished := true
	// Check if user is authenticated and is admin (optional enhancement)
	// For now, let's keep it simple: public access gets published only.
	// We can use query param if we want.
	if c.QueryParam("all") == "true" {
		onlyPublished = false
	}

	blogs, err := h.blogService.ListBlogs(db, onlyPublished)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch blogs"))
	}

	return c.JSON(http.StatusOK, response.Success(blogs))
}

// GetBlog returns a single blog post
// GET /api/v1/blogs/:id
func (h *BlogHandler) GetBlog(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	blog, err := h.blogService.GetBlogByID(db, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Blog not found"))
	}

	return c.JSON(http.StatusOK, response.Success(blog))
}

// CreateBlog creates a new blog post
// POST /api/v1/blogs
func (h *BlogHandler) CreateBlog(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var blog models.Blog
	if err := c.Bind(&blog); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Set author from context
	userIDStr, ok := c.Get("user_id").(string)
	if ok {
		blog.AuthorID, _ = uuid.Parse(userIDStr)
	}

	if err := h.blogService.CreateBlog(db, &blog); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create blog"))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Blog created successfully", blog))
}

// UpdateBlog updates an existing blog post
// PUT /api/v1/blogs/:id
func (h *BlogHandler) UpdateBlog(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	var blog models.Blog
	if err := c.Bind(&blog); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}
	blog.ID = id

	if err := h.blogService.UpdateBlog(db, &blog); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update blog"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Blog updated successfully", blog))
}

// DeleteBlog deletes a blog post
// DELETE /api/v1/blogs/:id
func (h *BlogHandler) DeleteBlog(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	if err := h.blogService.DeleteBlog(db, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete blog"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Blog deleted successfully", nil))
}
