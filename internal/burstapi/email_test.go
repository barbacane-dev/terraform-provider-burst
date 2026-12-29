package burstapi

import (
	"encoding/json"
	"fmt"
	"testing"
)

// Burst returns the email claim its identity provider sent, unchecked.
func TestAnyEmailBurstReturnsDecodes(t *testing.T) {
	for _, email := range []string{"alice@example.com", "bob", "", "carol@"} {
		var user AdminUser
		body := fmt.Sprintf(`{"id":"usr_1","username":"bob","email":%q}`, email)
		if err := json.Unmarshal([]byte(body), &user); err != nil {
			t.Fatalf("email %q: %v", email, err)
		}
		if user.Email == nil || *user.Email != email {
			t.Fatalf("email %q: decoded %v", email, user.Email)
		}
	}
}
