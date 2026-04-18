package middleware

import (
	"fmt"
	"strings"

	"backend/pkg"
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
)

// JWTClaimsExtractor extracts JWT claims into context without rejecting invalid tokens
func JWTClaimsExtractor(cfg *config.Config) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			authHeader := c.Request().Header.Get("Authorization")
			if authHeader == "" {
				return next(c) // No token — continue silently
			}
			parts := strings.Split(authHeader, " ")
			if len(parts) != 2 || parts[0] != "Bearer" {
				return next(c) // Malformed — continue silently
			}
			token, err := jwt.Parse(parts[1], func(t *jwt.Token) (interface{}, error) {
				if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
					return nil, fmt.Errorf("unexpected signing method")
				}
				return []byte(cfg.JWTSecret), nil
			})
			if err != nil || !token.Valid {
				return next(c) // Invalid token — continue silently (JWTMiddleware will reject on protected routes)
			}
			if claims, ok := token.Claims.(jwt.MapClaims); ok {
				if tid, ok := claims["tenant_id"].(string); ok && tid != "" {
					c.Set("jwt_tenant_id", tid)
				}
				// Write other claims too so JWTMiddleware can skip re-parsing (optional optimisation)
				c.Set("user_id", claims["sub"])
				c.Set("email", claims["email"])
				c.Set("role", claims["role"])
				c.Set("level", claims["level"])
				c.Set("jwt_pre_parsed", true)
			}
			return next(c)
		}
	}
}