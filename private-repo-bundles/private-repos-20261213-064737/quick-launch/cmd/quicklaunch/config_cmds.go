package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"quicklaunch/internal/engine"
	"quicklaunch/internal/service"
)

var chromiumExtID = regexp.MustCompile(`^[a-p]{32}$`)

// quicklaunch config extension-ids [list | add ID | remove ID] ; quicklaunch config firefox [allow|deny]
func cmdConfig(e *engine.Engine, args []string) error {
	if len(args) == 0 {
		return errors.New("config extension-ids [list|add ID|remove ID] | config firefox [allow|deny]")
	}
	switch args[0] {
	case "extension-ids":
		sub := "list"
		if len(args) > 1 {
			sub = args[1]
		}
		switch sub {
		case "list":
			c := e.Config()
			fmt.Printf("%s  (QuickLaunch's own unpacked builds, always allowed)\n", service.DevExtensionID)
			for _, id := range c.Extensions.IDs {
				fmt.Println(id)
			}
			fmt.Printf("firefox: %s\n", map[bool]string{false: "allowed to pair with the one-time code, then pinned", true: "denied"}[c.Extensions.DenyFirefox])
			return nil
		case "add", "remove":
			if len(args) != 3 {
				return fmt.Errorf("config extension-ids %s ID", sub)
			}
			id := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(args[2]), "chrome-extension://"), "extension://")
			id = strings.TrimSuffix(id, "/")
			if !chromiumExtID.MatchString(id) {
				return errors.New("a Chrome/Edge/Opera extension ID is 32 letters a-p (see chrome://extensions)")
			}
			return e.Update(func(c *engine.Config) {
				var out []string
				for _, x := range c.Extensions.IDs {
					if x != id {
						out = append(out, x)
					}
				}
				if sub == "add" {
					out = append(out, id)
				}
				c.Extensions.IDs = out
			})
		}
	case "firefox":
		if len(args) == 1 {
			fmt.Println(map[bool]string{false: "allow", true: "deny"}[e.Config().Extensions.DenyFirefox])
			return nil
		}
		if args[1] != "allow" && args[1] != "deny" {
			return errors.New("config firefox allow|deny")
		}
		return e.Update(func(c *engine.Config) { c.Extensions.DenyFirefox = args[1] == "deny" })
	}
	return fmt.Errorf("unknown config setting %q", args[0])
}
