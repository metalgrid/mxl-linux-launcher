package ui

import (
	"context"
	"fmt"
	"os"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
)

const (
	newsCardWidth  int32 = 258
	newsCardHeight int32 = 214
	newsCardGap    int32 = 12
	newsCardSlots        = 3
)

// newsFeed keeps network work off the SDL event loop. The response is decoded
// in the fetch goroutine and posted to the main thread as one payload
// (posts + error travel together, latest-wins); card textures are built when
// the render loop drains it, because SDL renderer operations belong on the
// render thread.
type newsFeed struct {
	ctx                  context.Context
	titleF, bodyF, metaF *ttf.Font
	scale                float32
	row                  *uui.Row
	bounds               sdl.Rect

	fetched uui.Notify[newsResult]
}

// newsResult is the outcome of one news fetch: the decoded posts and the
// fetch error are a single value so a drain never mixes them up.
type newsResult struct {
	posts []launcher.NewsItem
	err   error
}

func newNewsFeed(ctx context.Context, r *sdl.Renderer, scale float32, titleF, bodyF, metaF *ttf.Font) (*newsFeed, error) {
	f := &newsFeed{ctx: ctx, titleF: titleF, bodyF: bodyF, metaF: metaF, scale: scale}
	if err := f.setPosts(r, loadingNews()); err != nil {
		return nil, err
	}
	go f.fetch()
	return f, nil
}

func (f *newsFeed) fetch() {
	feed, err := launcher.FetchNews(f.ctx)
	var posts []launcher.NewsItem
	if err == nil {
		posts = feed.News
	}
	f.fetched.Send(newsResult{posts: posts, err: err})
}

// Size reserves the same three-card area as the original launcher layout even
// while the request is loading or the server returns fewer items.
func (f *newsFeed) Size() (int32, int32) {
	return newsCardWidth*newsCardSlots + newsCardGap*(newsCardSlots-1), newsCardHeight
}

func (f *newsFeed) SetRect(r sdl.Rect) { f.bounds = r }

func (f *newsFeed) Handle(e sdl.Event) {
	if f.row != nil {
		f.row.Handle(e)
	}
}

func (f *newsFeed) PointerAt(x, y float32) bool {
	return f.row != nil && f.row.PointerAt(x, y)
}

func (f *newsFeed) Draw(r *sdl.Renderer, scale float32) {
	f.scale = scale
	f.applyPending(r)
	f.row.SetRect(f.bounds)
	f.row.Draw(r, scale)
}

// applyPending drains at most one fetch outcome and builds the card row from
// it. It is one-shot by construction: Drain delivers the single payload once,
// and a failed card build is never retried (matching the previous applied
// flag). Main thread only: it allocates SDL textures.
func (f *newsFeed) applyPending(r *sdl.Renderer) {
	res, ok := f.fetched.Drain()
	if !ok {
		return
	}
	posts := res.posts
	if res.err != nil {
		fmt.Fprintln(os.Stderr, "news:", res.err)
		posts = unavailableNews()
	} else if len(posts) == 0 {
		posts = unavailableNews()
	}
	if err := f.setPosts(r, posts); err != nil {
		fmt.Fprintln(os.Stderr, "news cards:", err)
	}
}

func (f *newsFeed) setPosts(r *sdl.Renderer, posts []launcher.NewsItem) error {
	row := uui.NewRow()
	row.Justify = uui.JustifyCenter
	row.Gap = newsCardGap
	for _, post := range posts {
		card, err := uui.NewCard(r,
			f.titleF, f.bodyF, f.metaF,
			0, 0, newsCardWidth, newsCardHeight, f.scale,
			post.Title, post.Content, post.Footer())
		if err != nil {
			return err
		}
		if post.TopicID != "" {
			topicID := post.TopicID
			topicURL := launcher.NewsTopicURLFor(topicID)
			card.OnClick = func() { launcher.OpenURL(f.ctx, topicURL) }
		}
		row.Add(card, 0)
	}
	f.row = row
	return nil
}

func loadingNews() []launcher.NewsItem {
	return []launcher.NewsItem{{
		Title:   "Loading news…",
		Content: "Fetching the latest Median XL announcements.",
	}}
}

func unavailableNews() []launcher.NewsItem {
	return []launcher.NewsItem{{
		Title:   "News unavailable",
		Content: "The latest Median XL announcements could not be retrieved.",
	}}
}
