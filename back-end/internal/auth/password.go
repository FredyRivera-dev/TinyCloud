package auth

import "golang.org/x/crypto/bcrypt"

// dummyHash is a valid bcrypt hash of a fixed, random value that is never used
// as a real credential. Login compares against it when the identifier does not
// exist, so a missing account costs the same bcrypt work as a wrong password.
var dummyHash = []byte("$2a$10$7/m/23YJg7kNQQNaX7FpKOrYGoZ/G18lYr8MH6j7M4tEgTUovVq4m")

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// CheckPasswordDummy spends the same bcrypt work as CheckPassword without a
// real hash. Call it when the identifier does not exist so response timing
// does not reveal whether an account exists.
func CheckPasswordDummy(password string) {
	_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
}
