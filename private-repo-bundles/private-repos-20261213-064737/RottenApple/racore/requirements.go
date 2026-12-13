package racore

import (
	"context"
	"encoding/json"
	"net/http"

	"rottenapple/rarxai"
)

// Requirements is what the live build of an app needs from the person's machine beyond the listing: the
// data block and links from its signed manifest (docs/CONNECT.md). The launcher shows it on the install sheet.
type Requirements struct {
	AppID   string        `json:"appId"`
	Version string        `json:"version"`
	Data    *rarxai.Data  `json:"data"`
	Links   []rarxai.Link `json:"links"`
}

type dataBlob struct {
	Data  *rarxai.Data  `json:"data,omitempty"`
	Links []rarxai.Link `json:"links,omitempty"`
}

func dataJSON(m *rarxai.Manifest) string {
	if m.Data == nil && len(m.Links) == 0 {
		return ""
	}
	b, _ := json.Marshal(dataBlob{Data: m.Data, Links: m.Links})
	return string(b)
}

// LiveRequirements returns the requirements of the app's live build, for anyone who can see the app.
func (s *Service) LiveRequirements(ctx context.Context, viewer *Account, appID int64) (*Requirements, error) {
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	vis, err := s.visibleTo(ctx, app, viewer)
	if err != nil {
		return nil, err
	}
	if !vis {
		return nil, errNotFound
	}
	v, err := s.loadVersion(ctx, app.LiveVersion)
	if err != nil {
		return nil, err
	}
	b, err := s.getBuild(ctx, v.Build)
	if err != nil {
		return nil, err
	}
	out := &Requirements{AppID: app.AppID, Version: v.Version, Links: []rarxai.Link{}}
	if b.DataJSON != "" {
		var d dataBlob
		if err := json.Unmarshal([]byte(b.DataJSON), &d); err != nil {
			return nil, err
		}
		out.Data = d.Data
		if d.Links != nil {
			out.Links = d.Links
		}
	}
	return out, nil
}

func (s *Service) hRequirements(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	req, err := s.LiveRequirements(r.Context(), viewerOf(r), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, req)
	return nil
}
