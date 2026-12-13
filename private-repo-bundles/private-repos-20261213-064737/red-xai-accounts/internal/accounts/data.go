package accounts

import (
	"context"
	"errors"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

var errNotFound = aerr(404, "not_found", "Not found.")

func (s *Service) loadAccount(ctx context.Context, id string) (*Account, error) {
	var a Account
	ok, err := store.GetAs(ctx, s.st, kindAccount, id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &a, nil
}

func (s *Service) saveAccount(ctx context.Context, a *Account) error {
	a.UpdatedMs = s.nowMs()
	return store.PutAs(ctx, s.st, kindAccount, a.ID, a)
}

// Account loads an account by id.
func (s *Service) Account(ctx context.Context, id string) (*Account, error) {
	return s.loadAccount(ctx, id)
}

func (s *Service) lookupIndex(ctx context.Context, kind, folded string) (string, error) {
	var r indexRec
	ok, err := store.GetAs(ctx, s.st, kind, folded, &r)
	if err != nil || !ok {
		return "", err
	}
	return r.Account, nil
}

// AccountByLogin finds an account by username or email (case-insensitive).
func (s *Service) AccountByLogin(ctx context.Context, login string) (*Account, error) {
	var id string
	var err error
	if containsAt(login) {
		id, err = s.lookupIndex(ctx, kindEmail, rules.CanonicalEmail(login))
	} else {
		id, err = s.lookupIndex(ctx, kindUsername, rules.FoldUsername(login))
	}
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errNotFound
	}
	return s.loadAccount(ctx, id)
}

func containsAt(s string) bool {
	for _, r := range s {
		if r == '@' {
			return true
		}
	}
	return false
}

func (s *Service) addToIndex(ctx context.Context, kind, key, item string) error {
	var l listIdx
	if _, err := store.GetAs(ctx, s.st, kind, key, &l); err != nil {
		return err
	}
	if !contains(l.Items, item) {
		l.Items = append(l.Items, item)
	}
	return store.PutAs(ctx, s.st, kind, key, &l)
}

func (s *Service) removeFromIndex(ctx context.Context, kind, key, item string) error {
	var l listIdx
	ok, err := store.GetAs(ctx, s.st, kind, key, &l)
	if err != nil || !ok {
		return err
	}
	l.Items = without(l.Items, item)
	if len(l.Items) == 0 {
		return s.st.Delete(ctx, kind, key)
	}
	return store.PutAs(ctx, s.st, kind, key, &l)
}

func (s *Service) indexItems(ctx context.Context, kind, key string) ([]string, error) {
	var l listIdx
	_, err := store.GetAs(ctx, s.st, kind, key, &l)
	return l.Items, err
}

// AsError converts any error into an *Error (internal errors become a 500 with no detail).
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return aerr(500, "internal", "Something went wrong on our side. Try again later.")
}
