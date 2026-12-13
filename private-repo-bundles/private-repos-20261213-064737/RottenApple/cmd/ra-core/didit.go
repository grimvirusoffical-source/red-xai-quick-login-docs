package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"time"

	"rottenapple/racore"
)

// diditCheck creates exactly one Didit verification session and prints only the HTTP outcome and the
// shape of the answer (never the key, never the session token).
func diditCheck(args []string) error {
	fs := flag.NewFlagSet("didit-check", flag.ExitOnError)
	fs.Parse(args)
	key := os.Getenv("DIDIT_API_KEY")
	if key == "" {
		return errors.New("DIDIT_API_KEY is not set")
	}
	wf := os.Getenv("DIDIT_WORKFLOW_ID")
	d, err := racore.NewDidit(racore.DiditConfig{BaseURL: os.Getenv("DIDIT_BASE_URL"), APIKey: key, WorkflowID: wf,
		APIVersion: os.Getenv("DIDIT_API_VERSION")})
	if err != nil {
		return err
	}
	if wf == "" {
		fmt.Println("note: DIDIT_WORKFLOW_ID is not set; Didit should refuse the request (that still proves whether the key is accepted)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := d.CreateSession(ctx, "ra:check:0")
	if err != nil {
		var de *racore.DiditError
		if errors.As(err, &de) {
			fmt.Printf("HTTP %d: %s\n", de.Status, de.Detail)
			return nil
		}
		return err
	}
	host := ""
	if u, err := url.Parse(s.URL); err == nil {
		host = u.Host
	}
	fmt.Printf("HTTP 201: session created; status=%q, session_id present=%v, url host=%s, workflow_id present=%v\n",
		s.Status, s.SessionID != "", host, s.WorkflowID != "")
	return nil
}
