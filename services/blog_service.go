package services

import (
	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type BlogService struct {
}

func NewBlogService() *BlogService {
	return &BlogService{}
}

func (s *BlogService) ListBlogs(db *gorm.DB, onlyPublished bool) ([]models.Blog, error) {
	var blogs []models.Blog
	query := db.Order("created_at desc")
	if onlyPublished {
		query = query.Where("published = ?", true)
	}
	if err := query.Find(&blogs).Error; err != nil {
		return nil, err
	}
	return blogs, nil
}

func (s *BlogService) GetBlogByID(db *gorm.DB, id uuid.UUID) (*models.Blog, error) {
	var blog models.Blog
	if err := db.First(&blog, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &blog, nil
}

func (s *BlogService) CreateBlog(db *gorm.DB, blog *models.Blog) error {
	return db.Create(blog).Error
}

func (s *BlogService) UpdateBlog(db *gorm.DB, blog *models.Blog) error {
	return db.Save(blog).Error
}

func (s *BlogService) DeleteBlog(db *gorm.DB, id uuid.UUID) error {
	return db.Delete(&models.Blog{}, "id = ?", id).Error
}
