package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"quicklaunch/internal/storeapi"

	"rottenapple/racore"
)

// ListingDraft is the store listing QuickLaunch edits (Quick Post).
type ListingDraft struct {
	Name         string   `json:"name"`
	Tagline      string   `json:"tagline"`
	Description  string   `json:"description"`
	WhatsNew     string   `json:"whatsNew,omitempty"`
	Keywords     []string `json:"keywords,omitempty"`
	Genres       []string `json:"genres"`
	Tags         []string `json:"tags,omitempty"`
	AgeRating    string   `json:"ageRating"`
	ContentFlags []string `json:"contentFlags,omitempty"`
	PriceCents   *int64   `json:"priceCents,omitempty"`
	Source       string   `json:"source,omitempty"` // manual | template | ai (labelled)
}

// Problem is one validation finding.
type Problem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
	Block   bool   `json:"block"`
}

var prohibited = []struct {
	re  *regexp.Regexp
	why string
}{
	{regexp.MustCompile(`(?i)\b(100% safe|guaranteed safe|virus[- ]free|malware[- ]free)\b`), "the store cannot promise that; say \"reviewed and monitored\""},
	{regexp.MustCompile(`(?i)\b(approved|endorsed|certified) by (apple|rotten apple)\b`), "do not claim endorsement"},
	{regexp.MustCompile(`(?i)\bapp store\b`), "Rotten Apple is not Apple's App Store; do not use Apple's trademarks"},
	{regexp.MustCompile(`(?i)\b(#1|number one|best app ever)\b`), "unprovable ranking claim"},
}

// ValidateListing checks a draft against the store's rules (ra-core requires name, tagline,
// description ≥ 20 characters, genres and an age rating; the rest are QuickLaunch's checks).
func ValidateListing(l ListingDraft) []Problem {
	var p []Problem
	add := func(f, m string, b bool) { p = append(p, Problem{f, m, b}) }
	if strings.TrimSpace(l.Name) == "" {
		add("name", "required", true)
	} else if len([]rune(l.Name)) > 50 {
		add("name", "at most 50 characters", true)
	}
	if strings.TrimSpace(l.Tagline) == "" {
		add("tagline", "required", true)
	} else if len([]rune(l.Tagline)) > 80 {
		add("tagline", "at most 80 characters", true)
	}
	if n := len([]rune(l.Description)); n < 20 {
		add("description", "at least 20 characters", true)
	} else if n > 4000 {
		add("description", "at most 4000 characters", true)
	}
	if len(l.Genres) == 0 {
		add("genres", "pick at least one genre", true)
	}
	for _, g := range l.Genres {
		if !validGenre(g) {
			add("genres", fmt.Sprintf("%q is not a store genre (one of: %s)", g, strings.Join(racore.Genres, ", ")), true)
		}
	}
	switch l.AgeRating {
	case "everyone", "13+", "18+":
	default:
		add("ageRating", "must be everyone, 13+ or 18+", true)
	}
	if len(l.ContentFlags) > 0 && l.AgeRating != "18+" {
		add("ageRating", "content flags force 18+", true)
	}
	if len(l.Keywords) > 20 {
		add("keywords", "at most 20 keywords", false)
	}
	for _, f := range []struct{ n, v string }{{"name", l.Name}, {"tagline", l.Tagline}, {"description", l.Description}, {"whatsNew", l.WhatsNew}} {
		for _, pr := range prohibited {
			if pr.re.MatchString(f.v) {
				add(f.n, pr.why, true)
			}
		}
	}
	return p
}

// Template returns a free starting listing (Quick Post free tier).
func Template(name, genre string) ListingDraft {
	if genre == "" {
		genre = "utilities"
	}
	return ListingDraft{Name: name, Tagline: "A short line that says what " + name + " does",
		Description: name + " helps you … (say what it does, who it is for, and what makes it different; describe real features only).\n\nFeatures:\n• …\n• …",
		Genres:      []string{genre}, AgeRating: "everyone", Source: "template"}
}

// PushListing sends the listing to the store app (numeric id).
func (e *Engine) PushListing(ctx context.Context, app int64, l ListingDraft) (*storeapi.App, error) {
	for _, p := range ValidateListing(l) {
		if p.Block {
			return nil, fmt.Errorf("listing %s: %s", p.Field, p.Message)
		}
	}
	c, err := e.TokenClient()
	if err != nil {
		return nil, err
	}
	tags := append(append([]string{}, l.Tags...), l.Keywords...)
	return c.PutListing(ctx, app, storeapi.Listing{Name: &l.Name, Tagline: &l.Tagline, Description: &l.Description, Genres: l.Genres, Tags: tags,
		AgeRating: &l.AgeRating, ContentFlags: l.ContentFlags, PriceCents: l.PriceCents})
}

// AIConfig names the provider for Quick Post generation. Keys come from the secret store only.
type AIConfig struct {
	BaseURL   string `json:"baseUrl"` // OpenAI-compatible, e.g. https://api.x.ai/v1
	Model     string `json:"model"`
	KeySecret string `json:"keySecret"` // e.g. XAI_API_KEY or OPENAI_API_KEY
}

// GenerateListing writes listing text with AI (Quick Post Silver or Gold). It needs facts from the
// developer: AI only phrases what the app really does; the result is labelled "ai" for review.
func (e *Engine) GenerateListing(ctx context.Context, tier string, ai AIConfig, facts string, base ListingDraft) (*ListingDraft, error) {
	if tier != "silver" && tier != "gold" {
		return nil, errors.New("AI listing text is part of Quick Post Silver ($20/month) or Gold ($30/month); the free tier has templates and manual editing")
	}
	if strings.TrimSpace(facts) == "" {
		return nil, errors.New("describe what the app really does; AI only phrases it")
	}
	if ai.BaseURL == "" || ai.Model == "" || ai.KeySecret == "" {
		return nil, errors.New("set the AI provider (base URL, model and the secret name of its API key)")
	}
	key, err := e.secret(ai.KeySecret)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, fmt.Errorf("no secret named %s: run `quicklaunch secrets set %s`", ai.KeySecret, ai.KeySecret)
	}
	prompt := "Write a store listing for a desktop app on the Rotten Apple store (not Apple's App Store). Use ONLY these facts; do not invent features, awards, rankings or safety guarantees. " +
		"Reply with JSON {\"name\",\"tagline\" (<=80 chars),\"description\" (<=4000 chars),\"whatsNew\",\"keywords\" (<=10)}.\nApp name: " + base.Name + "\nFacts:\n" + facts
	body, _ := json.Marshal(map[string]interface{}{"model": ai.Model, "messages": []map[string]string{{"role": "user", "content": prompt}},
		"response_format": map[string]string{"type": "json_object"}})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(ai.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return nil, errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("the AI provider answered HTTP %d", resp.StatusCode)
	}
	var cr struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rb, &cr); err != nil || len(cr.Choices) == 0 {
		return nil, errors.New("the AI provider's answer was not understood")
	}
	out := base
	var g struct {
		Name, Tagline, Description, WhatsNew string
		Keywords                             []string
	}
	if err := json.Unmarshal([]byte(cr.Choices[0].Message.Content), &g); err != nil {
		return nil, errors.New("the AI answer was not the requested JSON")
	}
	if g.Name != "" {
		out.Name = g.Name
	}
	out.Tagline, out.Description, out.WhatsNew, out.Keywords, out.Source = g.Tagline, g.Description, g.WhatsNew, g.Keywords, "ai"
	return &out, nil
}

func validGenre(g string) bool {
	for _, x := range racore.Genres {
		if x == g {
			return true
		}
	}
	return false
}
