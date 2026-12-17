package auth

import (
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// The tests check what a password does, not how hard it is to break: the
// cheapest cost keeps them quick, most of all under the race detector.
func TestMain(m *testing.M) {
	passwordCost = bcrypt.MinCost
	os.Exit(m.Run())
}
