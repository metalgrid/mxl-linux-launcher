package launcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const sampleNews = `{
  "news": [
    {
      "topic_id": "86254",
      "title": "Season 40 stats",
      "content": "Take a look at Season 40 stats, which include the number of characters, classes, items and more.",
      "comments": 2,
      "date": "April 23, 2026"
    }
  ],
  "success": true
}`

func TestParseNews(t *testing.T) {
	feed, err := parseNews(strings.NewReader(sampleNews))
	if err != nil {
		t.Fatalf("parseNews: %v", err)
	}
	if !feed.Success {
		t.Fatal("Success = false, want true")
	}
	if len(feed.News) != 1 {
		t.Fatalf("len(News) = %d, want 1", len(feed.News))
	}
	item := feed.News[0]
	if item.TopicID != "86254" {
		t.Errorf("TopicID = %q, want 86254", item.TopicID)
	}
	if item.Title != "Season 40 stats" {
		t.Errorf("Title = %q, want Season 40 stats", item.Title)
	}
	if item.Content == "" || item.Comments != 2 || item.Date != "April 23, 2026" {
		t.Errorf("News item = %+v", item)
	}
}

func TestFetchNews(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleNews))
	}))
	defer server.Close()

	feed, err := fetchNews(context.Background(), server.Client(), server.URL)
	if err != nil {
		t.Fatalf("fetchNews: %v", err)
	}
	if len(feed.News) != 1 || feed.News[0].TopicID != "86254" {
		t.Fatalf("News = %+v", feed.News)
	}
}

func TestFetchNewsRejectsFailedResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusBadGateway)
	}))
	defer server.Close()

	if _, err := fetchNews(context.Background(), server.Client(), server.URL); err == nil {
		t.Fatal("fetchNews succeeded for a failed HTTP response")
	}
}

func TestFetchNewsRejectsUnsuccessfulPayload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"news": [], "success": false}`))
	}))
	defer server.Close()

	if _, err := fetchNews(context.Background(), server.Client(), server.URL); err == nil {
		t.Fatal("fetchNews succeeded for success=false payload")
	}
}

// fetchNews must propagate the request context so a cancelled fetch returns
// instead of hanging on a slow server.
func TestFetchNewsRespectsCanceledContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(sampleNews))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err := fetchNews(ctx, server.Client(), server.URL); err == nil {
		t.Fatal("fetchNews succeeded with an expired deadline")
	}
}

func TestNewsTopicURL(t *testing.T) {
	got := NewsTopicURLFor("86254")
	want := "https://forum.median-xl.com/viewtopic.php?t=86254"
	if got != want {
		t.Fatalf("NewsTopicURLFor = %q, want %q", got, want)
	}
}

func TestNewsFooter(t *testing.T) {
	item := NewsItem{Date: "April 23, 2026", Comments: 2}
	want := "April 23, 2026  ·  2 comments"
	if got := item.Footer(); got != want {
		t.Fatalf("Footer = %q, want %q", got, want)
	}
	if got := (NewsItem{}).Footer(); got != "" {
		t.Fatalf("empty Footer = %q, want empty", got)
	}
}
