package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	NewsURL = "https://forum.median-xl.com/api.php?mode=news&val=3"

	NewsTopicURL = "https://forum.median-xl.com/viewtopic.php?t="
)

// NewsItem is one announcement from the Median XL forum news feed.
type NewsItem struct {
	TopicID  string `json:"topic_id"`
	Title    string `json:"title"`
	Content  string `json:"content"`
	Comments int    `json:"comments"`
	Date     string `json:"date"`
}

// NewsFeed is the response returned by the forum API.
type NewsFeed struct {
	News    []NewsItem `json:"news"`
	Success bool       `json:"success"`
}

func FetchNews(ctx context.Context) (*NewsFeed, error) {
	return fetchNews(ctx, &http.Client{Timeout: 10 * time.Second}, NewsURL)
}

func fetchNews(ctx context.Context, client HTTPClient, endpoint string) (*NewsFeed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("news: %s", resp.Status)
	}

	feed, err := parseNews(resp.Body)
	if err != nil {
		return nil, err
	}
	if !feed.Success {
		return nil, fmt.Errorf("news: API returned success=false")
	}
	return feed, nil
}

func parseNews(r io.Reader) (*NewsFeed, error) {
	var feed NewsFeed
	if err := json.NewDecoder(r).Decode(&feed); err != nil {
		return nil, err
	}
	return &feed, nil
}

func NewsTopicURLFor(topicID string) string {
	return NewsTopicURL + url.QueryEscape(topicID)
}

func (n NewsItem) Footer() string {
	if n.Date == "" {
		return ""
	}
	return fmt.Sprintf("%s  ·  %d comments", n.Date, n.Comments)
}
