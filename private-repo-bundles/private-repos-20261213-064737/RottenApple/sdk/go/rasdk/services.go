package rasdk

import (
	"context"
	"encoding/json"
)

// ---- launcher.settings

// Setting is one entry of the app's settings page.
type Setting struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// SettingsList returns every setting id with its current value.
func (c *Client) SettingsList(ctx context.Context) (map[string]string, error) {
	var out map[string]string
	return out, c.Call(ctx, "settings.list", nil, &out)
}

func (c *Client) SettingGet(ctx context.Context, id string) (string, error) {
	var out Setting
	err := c.Call(ctx, "settings.get", map[string]string{"id": id}, &out)
	return out.Value, err
}

func (c *Client) SettingSet(ctx context.Context, id, value string) error {
	return c.Call(ctx, "settings.set", map[string]string{"id": id, "value": value}, nil)
}

// ---- launcher.window

// WindowClaim tells the launcher the app handles window.exitRequested and friends itself.
func (c *Client) WindowClaim(ctx context.Context) error { return c.Call(ctx, "window.claim", nil, nil) }

// WindowAck answers a window event by id.
func (c *Client) WindowAck(ctx context.Context, id string) error {
	return c.Call(ctx, "window.ack", map[string]string{"id": id}, nil)
}

// ---- store.listing, license, updates

// Listing is the app's own store listing.
type Listing struct {
	ID         int64    `json:"id"`
	AppID      string   `json:"appId"`
	Name       string   `json:"name"`
	Tagline    string   `json:"tagline"`
	AgeRating  string   `json:"ageRating"`
	Platforms  []string `json:"platforms"`
	PriceCents int64    `json:"priceCents"`
	Version    string   `json:"version"`
	Build      int      `json:"build"`
}

func (c *Client) Listing(ctx context.Context) (*Listing, error) {
	var out Listing
	return &out, c.Call(ctx, "listing.get", nil, &out)
}

// LicenseCheck reports whether the signed-in person may use the app (owned, or free).
func (c *Client) LicenseCheck(ctx context.Context) (bool, error) {
	var out struct {
		Owned bool `json:"owned"`
	}
	err := c.Call(ctx, "license.check", nil, &out)
	return out.Owned, err
}

// UpdateInfo says whether a newer build is in the store. The launcher installs it; apps never update
// themselves.
type UpdateInfo struct {
	Installed  string `json:"installed"`
	Build      int    `json:"build"`
	Available  string `json:"available"`
	AvailBuild int    `json:"availableBuild"`
	Newer      bool   `json:"newer"`
	Stale      bool   `json:"stale"`
}

func (c *Client) UpdatesStatus(ctx context.Context) (*UpdateInfo, error) {
	var out UpdateInfo
	return &out, c.Call(ctx, "updates.status", nil, &out)
}

// ---- crash

// CrashReport sends a crash (the launcher strips personal data and adds the version). It returns the
// crash signature the developer sees.
func (c *Client) CrashReport(ctx context.Context, exception, message string, stack []string) (string, error) {
	var out struct {
		Signature string `json:"signature"`
	}
	err := c.Call(ctx, "crash.report", map[string]interface{}{"exception": exception, "message": message, "stack": stack}, &out)
	return out.Signature, err
}

func (c *Client) CrashBreadcrumb(ctx context.Context, text string) error {
	return c.Call(ctx, "crash.breadcrumb", map[string]string{"text": text}, nil)
}

// ---- analytics (the person can switch analytics off in the launcher; calls then succeed and drop)

func (c *Client) AnalyticsEvent(ctx context.Context, name string, props map[string]interface{}) error {
	return c.Call(ctx, "analytics.event", map[string]interface{}{"name": name, "props": props}, nil)
}

func (c *Client) AnalyticsScreen(ctx context.Context, name string) error {
	return c.Call(ctx, "analytics.screen", map[string]interface{}{"name": name}, nil)
}

func (c *Client) AnalyticsSetUserProperty(ctx context.Context, key string, value interface{}) error {
	return c.Call(ctx, "analytics.setUserProperty", map[string]interface{}{"key": key, "value": value}, nil)
}

func (c *Client) AnalyticsFlush(ctx context.Context) error {
	return c.Call(ctx, "analytics.flush", nil, nil)
}

// ---- notifications (off by default: the person must allow them for this app)

// NotificationsRequest asks the person for permission (once; later calls return the answer).
func (c *Client) NotificationsRequest(ctx context.Context) (bool, error) {
	var out struct {
		Granted bool `json:"granted"`
	}
	err := c.Call(ctx, "notifications.request", nil, &out)
	return out.Granted, err
}

// NotificationSchedule shows a notification at atMs (0 = now). Title 1-64 characters, body up to 240.
func (c *Client) NotificationSchedule(ctx context.Context, id, title, body string, atMs int64) error {
	return c.Call(ctx, "notifications.schedule", map[string]interface{}{"id": id, "title": title, "body": body, "atMs": atMs}, nil)
}

func (c *Client) NotificationCancel(ctx context.Context, id string) error {
	return c.Call(ctx, "notifications.cancel", map[string]string{"id": id}, nil)
}

// ---- data link (RedX through the launcher; the app never holds the key)

// DataInfo is the state of the app's data link.
type DataInfo map[string]interface{}

func (c *Client) DataInfo(ctx context.Context) (DataInfo, error) {
	var out DataInfo
	return out, c.Call(ctx, "data.info", nil, &out)
}

func (c *Client) DataGet(ctx context.Context, key string) (value string, found bool, err error) {
	var out struct {
		Value string `json:"value"`
		Found bool   `json:"found"`
	}
	err = c.Call(ctx, "data.get", map[string]string{"key": key}, &out)
	return out.Value, out.Found, err
}

func (c *Client) DataPut(ctx context.Context, key, value string) error {
	return c.Call(ctx, "data.put", map[string]string{"key": key, "value": value}, nil)
}

func (c *Client) DataDelete(ctx context.Context, key string) error {
	return c.Call(ctx, "data.delete", map[string]string{"key": key}, nil)
}

// DataQuery runs a read-only BoxQL {Get[]} on the app's own file.
func (c *Client) DataQuery(ctx context.Context, q string, params map[string]string) (json.RawMessage, error) {
	var out json.RawMessage
	return out, c.Call(ctx, "data.query", map[string]interface{}{"q": q, "params": params}, &out)
}

// ---- core pay

// Purchase is the result of a confirmed purchase.
type Purchase struct {
	Product string `json:"product"`
	Status  string `json:"status"`
	Order   int64  `json:"order"`
}

// Purchase asks the launcher to sell an in-app product. The launcher shows its own purchase sheet; the
// app never sees payment details.
func (c *Client) Purchase(ctx context.Context, product string) (*Purchase, error) {
	var out Purchase
	return &out, c.Call(ctx, "pay.purchase", map[string]string{"product": product}, &out)
}

// Restore lists what the person owns for this app.
func (c *Client) Restore(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	return out, c.Call(ctx, "pay.restore", nil, &out)
}

// ---- core players

// Player is the person's public Core Players identity.
type Player struct {
	Handle    string `json:"handle"`
	Avatar    string `json:"avatar"`
	Available bool   `json:"available"`
}

func (c *Client) Player(ctx context.Context) (*Player, error) {
	var out Player
	return &out, c.Call(ctx, "coreplayers.profile", nil, &out)
}

// UnlockAchievement unlocks an achievement once (key: lowercase letters, digits, _ . -). New reports
// whether this call unlocked it.
func (c *Client) UnlockAchievement(ctx context.Context, key string) (newlyUnlocked bool, err error) {
	var out struct {
		New bool `json:"new"`
	}
	err = c.Call(ctx, "coreplayers.achievements", map[string]string{"unlock": key}, &out)
	return out.New, err
}

// Achievements lists this app's unlocked achievements for the signed-in person.
func (c *Client) Achievements(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	return out, c.Call(ctx, "coreplayers.achievements", nil, &out)
}

// SubmitScore posts a score (higher is better); it returns the person's best on that board.
func (c *Client) SubmitScore(ctx context.Context, board string, score int64) (int64, error) {
	var out struct {
		Best int64 `json:"best"`
	}
	err := c.Call(ctx, "coreplayers.leaderboard", map[string]interface{}{"board": board, "score": score}, &out)
	return out.Best, err
}

// LeaderRow is one public leaderboard row.
type LeaderRow struct {
	Rank   int    `json:"rank"`
	Handle string `json:"handle"`
	Avatar string `json:"avatar"`
	Score  int64  `json:"score"`
	Mine   bool   `json:"mine"`
}

// Leaderboard returns the top rows of a board (limit 1-100, 0 = 25).
func (c *Client) Leaderboard(ctx context.Context, board string, limit int) ([]LeaderRow, error) {
	var out struct {
		Rows []LeaderRow `json:"rows"`
	}
	err := c.Call(ctx, "coreplayers.leaderboard", map[string]interface{}{"board": board, "limit": limit}, &out)
	return out.Rows, err
}

// LoadSave reads a cloud save slot; version 0 means it does not exist.
func (c *Client) LoadSave(ctx context.Context, slot string) (data []byte, version int64, err error) {
	var out struct {
		Data    []byte `json:"data"`
		Version int64  `json:"version"`
	}
	err = c.Call(ctx, "coreplayers.cloudsave", map[string]string{"slot": slot}, &out)
	return out.Data, out.Version, err
}

// StoreSave writes a slot (at most 64 KiB). ifVersion is the version it replaces (0 = new slot);
// a mismatch fails, so two devices cannot silently overwrite each other.
func (c *Client) StoreSave(ctx context.Context, slot string, data []byte, ifVersion int64) (int64, error) {
	var out struct {
		Version int64 `json:"version"`
	}
	err := c.Call(ctx, "coreplayers.cloudsave", map[string]interface{}{"slot": slot, "data": data, "ifVersion": ifVersion}, &out)
	return out.Version, err
}

// ---- connections

// ServiceStatus reports whether RedX or Gendragoon is connected (never a key).
func (c *Client) ServiceStatus(ctx context.Context, service string) (json.RawMessage, error) {
	var out json.RawMessage
	return out, c.Call(ctx, service+".status", nil, &out)
}
