package knowledge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestKnowledgeRetryClientRejectsInvalidIdentityAndNegativeCount(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("invalid retry reached remote") }))
	defer remote.Close()
	client := NewClient(remote.URL)
	for _, value := range []struct {
		id    string
		count int
	}{
		{"", 0}, {" ", 0}, {".", 0}, {"..", 0}, {"../other", 0}, {"one/two", 0}, {"job ", 0}, {"job", -1},
	} {
		job, err := client.RetryJob(context.Background(), "token", value.id, value.count)
		if err == nil || job.ID != "" {
			t.Errorf("invalid request accepted: %+v", value)
		}
	}
}
