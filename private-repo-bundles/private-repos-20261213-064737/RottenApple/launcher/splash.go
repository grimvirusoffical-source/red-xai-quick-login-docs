package launcher

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Splash policy (SPEC §10.2). The animation itself is launcher/ui/splash.*; this file decides which
// one to play, for how long, and whether a custom one is acceptable.

const (
	DefaultSplashMs = 3200 // the storyboard in SPEC Appendix B
	ShortSplashMs   = 1400 // not the first launch of this app today
	ReducedSplashMs = 600  // Reduce Motion: a static fade
	MaxCustomMs     = 5000
	MaxCustomBytes  = 15 << 20
	MaxFlashHz      = 3.0
)

// SplashKind names what the window should show.
type SplashKind string

const (
	SplashDefault SplashKind = "default"
	SplashShort   SplashKind = "short"   // the default animation, trimmed
	SplashReduced SplashKind = "reduced" // static fade
	SplashCustom  SplashKind = "custom"
	SplashNone    SplashKind = "none"
)

// CustomSplash describes a developer's splash after the review pipeline measured it.
type CustomSplash struct {
	Bytes      int64
	DurationMs int
	FlashHz    float64 // worst case in any one second; see FlashRate
}

// SplashInput is everything the decision depends on.
type SplashInput struct {
	Mode             string // manifest launcher.splash.mode: default | custom | skip
	MegaLicense      bool   // from the entitlement ticket; a lapsed license is false
	UserSkip         bool   // the user's own "shorten the splash" setting (launcher.skipSplash): short, never none
	ReduceMotion     bool
	FirstLaunchToday bool
	Custom           *CustomSplash
}

// SplashPlan is the decision, with a plain-words reason for logs and the Dev page.
type SplashPlan struct {
	Kind       SplashKind `json:"kind"`
	DurationMs int        `json:"durationMs"`
	Reason     string     `json:"reason"`
}

// StillImageExts are the custom splash files that cannot flash, so they need no flash-rate check. Animated
// and video files (.gif .mp4 .webm) are allowed by the manifest but are NOT played yet: the flash-rate check
// (FlashRate on measured frames) exists as a function, and nothing in the launcher measures frames.
var StillImageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true}

// CustomSplashFor builds the CustomSplash for an installed app, or says why there is none.
// A still image is a CustomSplash with FlashHz 0 (it cannot flash); anything else returns a reason.
func CustomSplashFor(in *Installed, buildDir string) (*CustomSplash, string) {
	if in.SplashMode != "custom" || in.SplashAsset == "" {
		return nil, ""
	}
	ext := strings.ToLower(filepath.Ext(in.SplashAsset))
	if !StillImageExts[ext] {
		return nil, "an animated or video splash needs a flash-rate check that is not built"
	}
	if buildDir == "" {
		return nil, "the splash file could not be found"
	}
	fi, err := os.Stat(filepath.Join(buildDir, filepath.FromSlash(in.SplashAsset)))
	if err != nil || !fi.Mode().IsRegular() {
		return nil, "the splash file could not be found"
	}
	return &CustomSplash{Bytes: fi.Size(), DurationMs: in.SplashMs, FlashHz: 0}, ""
}

// ValidateCustomSplash applies the limits a custom splash must meet.
func ValidateCustomSplash(c CustomSplash) error {
	switch {
	case c.Bytes <= 0 || c.Bytes > MaxCustomBytes:
		return fmt.Errorf("custom splash must be 1 byte to 15 MB (it is %d bytes)", c.Bytes)
	case c.DurationMs <= 0 || c.DurationMs > MaxCustomMs:
		return fmt.Errorf("custom splash must be at most 5 seconds (it is %d ms)", c.DurationMs)
	case math.IsNaN(c.FlashHz) || c.FlashHz > MaxFlashHz:
		return fmt.Errorf("custom splash flashes %.1f times a second; the limit is 3", c.FlashHz)
	}
	return nil
}

// PlanSplash applies, in order: the user's own choices (reduce motion, skip), the developer's mode if
// the Mega license allows it, then the default timing.
func PlanSplash(in SplashInput) SplashPlan {
	// Reduce Motion beats everything, including a custom animation: the user asked not to see motion.
	if in.ReduceMotion {
		return SplashPlan{SplashReduced, ReducedSplashMs, "reduce motion is on"}
	}
	mode := in.Mode
	note := ""
	if (mode == "skip" || mode == "custom") && !in.MegaLicense {
		note = "; the developer's " + mode + " splash needs a Mega license that is not active, so the default plays"
		mode = "default"
	}
	switch mode {
	case "skip":
		return SplashPlan{SplashNone, 0, "the developer skips the splash (Mega license)"}
	case "custom":
		if in.Custom == nil {
			return defaultSplash(in, "the custom splash is missing, so the default plays")
		}
		if err := ValidateCustomSplash(*in.Custom); err != nil {
			return defaultSplash(in, err.Error()+", so the default plays")
		}
		d := in.Custom.DurationMs
		if !in.FirstLaunchToday && d > ShortSplashMs {
			d = ShortSplashMs
		}
		return SplashPlan{SplashCustom, d, "custom splash (Mega license)"}
	}
	if in.UserSkip {
		// Josh: the Rotten Apple splash always plays unless the developer holds the Mega license. A user's
		// setting can only shorten it (D8, D22), never remove it.
		return SplashPlan{SplashShort, ShortSplashMs, "you chose the short splash" + note}
	}
	return defaultSplash(in, "default splash"+note)
}

func defaultSplash(in SplashInput, why string) SplashPlan {
	if in.FirstLaunchToday {
		return SplashPlan{SplashDefault, DefaultSplashMs, why}
	}
	return SplashPlan{SplashShort, ShortSplashMs, why + "; shorter because it already played today"}
}

// FlashRate estimates the worst number of flashes in any one second from per-frame average relative
// luminance (0..1) at fps. A flash is a pair of opposing luminance changes of at least 0.1. This is a
// simplified reading of WCAG 2.3.1 "general flash": it ignores area and red-saturation rules, so it is
// a screening check for the review pipeline, not a certified photosensitivity test.
func FlashRate(lum []float64, fps float64) float64 {
	if len(lum) < 3 || fps <= 0 {
		return 0
	}
	const step = 0.1
	ref, dir := lum[0], 0
	var times []float64
	for i := 1; i < len(lum); i++ {
		d := lum[i] - ref
		switch {
		case dir == 0:
			if math.Abs(d) >= step {
				dir = sign(d)
				times = append(times, float64(i)/fps)
				ref = lum[i]
			}
		case (dir > 0 && d > 0) || (dir < 0 && d < 0):
			ref = lum[i] // the same swing keeps going
		case math.Abs(d) >= step:
			dir = -dir
			times = append(times, float64(i)/fps)
			ref = lum[i]
		}
	}
	worst := 0
	for i := range times {
		n := 0
		for j := i; j < len(times) && times[j]-times[i] < 1.0; j++ {
			n++
		}
		if n > worst {
			worst = n
		}
	}
	return float64(worst) / 2
}

func sign(x float64) int {
	if x < 0 {
		return -1
	}
	return 1
}
