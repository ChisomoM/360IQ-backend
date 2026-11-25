package db

import "gorm.io/gorm"

// UseConnectionForTest makes GetDB return g and returns a function that puts the
// previous connection back. It exists so tests can run code that reads the
// global connection (tenant onboarding) against a throwaway schema.
func UseConnectionForTest(g *gorm.DB) (restore func()) {
	if instance == nil {
		instance = &Manager{}
	}
	instance.mu.Lock()
	prev := instance.db
	instance.db = g
	instance.mu.Unlock()
	return func() {
		instance.mu.Lock()
		instance.db = prev
		instance.mu.Unlock()
	}
}
