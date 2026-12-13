package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
)

// R25: coreplayers.achievements / leaderboard / cloudsave go to the signed-in store's per-app Core
// Players data. The app id is always the calling app's (the host passes it), so an app can only reach
// its own achievements, boards and saves. friends and presence stay not_implemented.

// CoreGame backs the three game methods; method is the full JSON-RPC method name.
type CoreGame func(ctx context.Context, appID, method string, params json.RawMessage) (interface{}, error)

func (c *StoreClient) call(ctx context.Context, method, path string, body, out interface{}) error {
	if c.Token == "" {
		return errors.New("sign in first")
	}
	resp, err := c.req(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return c.readErr(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// CoreGameCall performs one game method for appID against the store.
func (c *StoreClient) CoreGameCall(ctx context.Context, appID, method string, params json.RawMessage) (interface{}, error) {
	var p struct {
		Unlock    string  `json:"unlock"`
		Board     string  `json:"board"`
		Score     *int64  `json:"score"`
		Limit     int     `json:"limit"`
		Slot      string  `json:"slot"`
		Data      *string `json:"data"`
		IfVersion *int64  `json:"ifVersion"`
	}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
	}
	base := "/v1/coreplayers/apps/" + url.PathEscape(appID)
	var out map[string]interface{}
	var err error
	switch method {
	case "coreplayers.achievements":
		if p.Unlock != "" {
			err = c.call(ctx, "POST", base+"/achievements", map[string]string{"key": p.Unlock}, &out)
		} else {
			err = c.call(ctx, "GET", base+"/achievements", nil, &out)
		}
	case "coreplayers.leaderboard":
		path := base + "/leaderboards/" + url.PathEscape(p.Board)
		if p.Score != nil {
			err = c.call(ctx, "POST", path, map[string]int64{"score": *p.Score}, &out)
		} else {
			q := ""
			if p.Limit > 0 {
				q = "?limit=" + itoa(p.Limit)
			}
			err = c.call(ctx, "GET", path+q, nil, &out)
		}
	case "coreplayers.cloudsave":
		path := base + "/saves/" + url.PathEscape(p.Slot)
		if p.Data != nil {
			err = c.call(ctx, "PUT", path, map[string]interface{}{"data": *p.Data, "ifVersion": p.IfVersion}, &out)
		} else {
			err = c.call(ctx, "GET", path, nil, &out)
		}
	default:
		return nil, errors.New("unknown method")
	}
	return out, err
}
