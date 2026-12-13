package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"

	"quicklaunch/internal/engine"
)

// developer side
func cmdTesters(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		return errors.New("testers list|invite|remove|release --app ID ...")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("testers "+sub, flag.ContinueOnError)
	app := fs.String("app", "", "app id")
	email := fs.String("email", "", "tester's email (invite)")
	inv := fs.Int64("invite", 0, "invite id (remove)")
	b := fs.Int64("build", 0, "build id (release)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch sub {
	case "list":
		l, err := e.Testers(ctx, *app)
		if err != nil {
			return err
		}
		out(l, func() {
			fmt.Printf("%d tester(s) (max %d; verified email required: %v)\n", len(l.Testers), l.Max, l.VerifiedRequired)
			for _, t := range l.Testers {
				fmt.Printf("  #%d %-30s %s\n", t.ID, t.Email, t.State)
			}
			for _, r := range l.Releases {
				fmt.Printf("  released to testers: build %d (%s %d)\n", r.Build, r.Version, r.BuildNum)
			}
		})
		return nil
	case "invite":
		t, err := e.InviteTester(ctx, *app, *email)
		if err != nil {
			return err
		}
		fmt.Printf("invited %s (#%d); they accept in QuickLaunch (`quicklaunch tester accept %d`) or on the store\n", t.Email, t.ID, t.ID)
		return nil
	case "remove":
		if err := e.RemoveTester(ctx, *app, *inv); err != nil {
			return err
		}
		fmt.Println("removed invite", *inv)
		return nil
	case "release":
		r, err := e.ReleaseToTesters(ctx, *b, *app)
		if err != nil {
			return err
		}
		fmt.Printf("build %d released to testers (scanned first; testers see it as NOT reviewed)\n", r.Build)
		return nil
	}
	return fmt.Errorf("unknown testers command %q", sub)
}

// tester side
func cmdTester(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		return errors.New("tester invites|accept ID|decline ID|apps|download APP")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("tester "+sub, flag.ContinueOnError)
	code := fs.String("code", "", "two-factor code")
	dir := fs.String("dir", "", "where to save the build")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	switch sub {
	case "invites":
		l, notice, err := e.MyInvites(ctx)
		if err != nil {
			return err
		}
		out(l, func() {
			for _, i := range l {
				fmt.Printf("  #%d %s (%s) %s\n", i.ID, i.AppName, i.AppID, i.State)
			}
			fmt.Println(notice)
		})
		return nil
	case "accept", "decline":
		id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
		if err != nil {
			return fmt.Errorf("tester %s INVITE_ID", sub)
		}
		c := *code
		if c == "" {
			c = readLine("Two-factor code")
		}
		i, err := e.AnswerInvite(ctx, id, sub == "accept", c)
		if err != nil {
			return err
		}
		fmt.Printf("invite #%d is %s. Tester builds are NOT reviewed by the store; install them only if you trust the developer.\n", i.ID, i.State)
		return nil
	case "apps":
		l, err := e.TesterApps(ctx)
		if err != nil {
			return err
		}
		out(l, func() {
			for _, a := range l {
				latest := "no build yet"
				if a.Latest != nil {
					latest = fmt.Sprintf("build %d (%s %d)", a.Latest.Build, a.Latest.Version, a.Latest.BuildNum)
				}
				fmt.Printf("  app %d %s (%s): %s\n", a.Invite.App, a.Invite.AppName, a.Invite.AppID, latest)
			}
		})
		return nil
	case "download":
		app, err := strconv.ParseInt(fs.Arg(0), 10, 64)
		if err != nil {
			return errors.New("tester download APP (the number from `tester apps`)")
		}
		c := *code
		if c == "" {
			c = readLine("Two-factor code")
		}
		p, b, err := e.DownloadTesterBuild(ctx, app, c, *dir)
		if err != nil {
			return err
		}
		fmt.Printf("saved %s (build %d, NOT reviewed). Record your time with: quicklaunch test record --build %d -- open /path/to/App.app\n", p, b, b)
		return nil
	}
	return fmt.Errorf("unknown tester command %q", sub)
}
