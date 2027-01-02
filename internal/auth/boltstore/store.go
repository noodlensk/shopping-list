// Package boltstore keeps logins, codes and tokens in BoltDB.
package boltstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/boltdb/bolt"
	"github.com/noodlensk/shopping-list/internal/access"
)

// A grant is the access that one login gave: its code and all tokens that came from it share a number.
var (
	ownerBucket  = []byte("auth_owner")
	loginsBucket = []byte("auth_logins") // hash of the login secret -> access.Login
	codesBucket  = []byte("auth_codes")  // hash of the code -> codeRecord
	tokensBucket = []byte("auth_tokens") // hash of the token -> tokenRecord

	ownerKey = []byte("google_sub")
)

type codeRecord struct {
	Grant uint64
	access.Code
}

type tokenRecord struct {
	Grant   uint64
	Refresh bool // otherwise it is an access token
	access.RefreshToken
}

// Store implements auth.Store.
type Store struct{ db *bolt.DB }

// New creates the buckets.
func New(db *bolt.DB) (*Store, error) {
	err := db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{ownerBucket, loginsBucket, codesBucket, tokensBucket} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("create auth buckets: %w", err)
	}

	return &Store{db: db}, nil
}

// AddLogin stores a login and removes those that expired before now.
func (s *Store) AddLogin(_ context.Context, id access.Secret, l access.Login, now time.Time) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if err := deleteIf(tx.Bucket(loginsBucket), func(old access.Login) bool { return old.ExpiresAt.Before(now) }); err != nil {
			return err
		}

		return put(tx.Bucket(loginsBucket), id.Hash(), l)
	})
}

// Login finds a login that has not expired.
func (s *Store) Login(_ context.Context, id access.Secret, now time.Time) (access.Login, error) {
	var l access.Login

	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		l, err = liveLogin(tx, id, now)

		return err
	})

	return l, err
}

// TakeLogin finds a login that has not expired and removes it, so each works once.
func (s *Store) TakeLogin(_ context.Context, id access.Secret, now time.Time) (access.Login, error) {
	var l access.Login

	err := s.db.Update(func(tx *bolt.Tx) error {
		var err error
		if l, err = liveLogin(tx, id, now); err != nil {
			return err
		}

		return tx.Bucket(loginsBucket).Delete(id.Hash())
	})

	return l, err
}

func liveLogin(tx *bolt.Tx, id access.Secret, now time.Time) (access.Login, error) {
	l, err := get[access.Login](tx.Bucket(loginsBucket), id.Hash())
	if err == nil && !l.ExpiresAt.After(now) {
		err = access.ErrNotFound
	}

	if err != nil {
		return access.Login{}, err
	}

	return l, nil
}

// Grant lets a client in through a new code, if admit accepts the current owner.
func (s *Store) Grant(_ context.Context, code access.Secret, c access.Code, admit func(*access.Owner) error) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		owner := access.Owner(tx.Bucket(ownerBucket).Get(ownerKey))
		if err := admit(&owner); err != nil {
			return err
		}

		if err := tx.Bucket(ownerBucket).Put(ownerKey, []byte(owner)); err != nil {
			return fmt.Errorf("remember owner: %w", err)
		}

		codes := tx.Bucket(codesBucket)

		id, err := codes.NextSequence()
		if err != nil {
			return fmt.Errorf("new grant: %w", err)
		}

		return put(codes, code.Hash(), codeRecord{Grant: id, Code: c})
	})
}

// RedeemCode stores the tokens given for a code, if redeem accepts it.
func (s *Store) RedeemCode(_ context.Context, code access.Secret, next access.Tokens, redeem func(*access.Code) error) error {
	return s.decide(func(tx *bolt.Tx) (uint64, error, error) {
		codes := tx.Bucket(codesBucket)

		c, err := get[codeRecord](codes, code.Hash())
		if err != nil {
			return 0, nil, err
		}

		if refused := redeem(&c.Code); refused != nil {
			return c.Grant, refused, nil
		}

		// A used code stays as long as its grant, so that using it again is noticed.
		if err := put(codes, code.Hash(), c); err != nil {
			return 0, nil, err
		}

		return c.Grant, nil, addTokens(tx, c.Grant, c.ClientID, next)
	})
}

// RotateRefreshToken stores the tokens given for a refresh token, if rotate accepts it.
func (s *Store) RotateRefreshToken(_ context.Context, token access.Secret, next access.Tokens, rotate func(*access.RefreshToken) error) error {
	return s.decide(func(tx *bolt.Tx) (uint64, error, error) {
		tokens := tx.Bucket(tokensBucket)

		t, err := get[tokenRecord](tokens, token.Hash())
		if err == nil && !t.Refresh {
			err = access.ErrNotFound
		}

		if err != nil {
			return 0, nil, err
		}

		if refused := rotate(&t.RefreshToken); refused != nil {
			return t.Grant, refused, nil
		}

		if err := put(tokens, token.Hash(), t); err != nil {
			return 0, nil, err
		}

		return t.Grant, nil, addTokens(tx, t.Grant, t.ClientID, next)
	})
}

// decide runs an exchange that returns the grant, why it was refused, and a storage error.
// The refusal is returned only after the transaction, because an error inside would roll the end
// of the grant back.
func (s *Store) decide(exchange func(*bolt.Tx) (grant uint64, refused, err error)) error {
	var refused error

	err := s.db.Update(func(tx *bolt.Tx) error {
		grant, reason, err := exchange(tx)
		if err != nil {
			return err
		}

		refused = reason
		if errors.Is(refused, access.ErrEnded) {
			return endGrant(tx, grant)
		}

		return nil
	})
	if err != nil {
		return err
	}

	return refused
}

func addTokens(tx *bolt.Tx, grant uint64, clientID string, t access.Tokens) error {
	tokens := tx.Bucket(tokensBucket)

	if err := put(tokens, t.Access.Hash(), tokenRecord{
		Grant: grant, RefreshToken: access.RefreshToken{ClientID: clientID, ExpiresAt: t.AccessExpiresAt},
	}); err != nil {
		return err
	}

	if t.Refresh != "" {
		if err := put(tokens, t.Refresh.Hash(), tokenRecord{
			Grant: grant, Refresh: true, RefreshToken: access.RefreshToken{ClientID: clientID, ExpiresAt: t.RefreshExpiresAt},
		}); err != nil {
			return err
		}
	}

	return deleteIf(tokens, func(old tokenRecord) bool { return old.ExpiresAt.Before(t.IssuedAt) })
}

func endGrant(tx *bolt.Tx, grant uint64) error {
	if err := deleteIf(tx.Bucket(codesBucket), func(c codeRecord) bool { return c.Grant == grant }); err != nil {
		return err
	}

	return deleteIf(tx.Bucket(tokensBucket), func(t tokenRecord) bool { return t.Grant == grant })
}

// AccessToken finds an access token that has not expired.
func (s *Store) AccessToken(_ context.Context, token access.Secret, now time.Time) (clientID string, expires time.Time, err error) {
	var t tokenRecord

	err = s.db.View(func(tx *bolt.Tx) error {
		var err error

		t, err = get[tokenRecord](tx.Bucket(tokensBucket), token.Hash())
		if err == nil && (t.Refresh || !t.ExpiresAt.After(now)) {
			err = access.ErrNotFound
		}

		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}

	return t.ClientID, t.ExpiresAt, nil
}

// SignOut ends all access. The remembered Google account stays.
func (s *Store) SignOut(context.Context) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{loginsBucket, codesBucket, tokensBucket} {
			if err := tx.DeleteBucket(name); err != nil {
				return fmt.Errorf("sign out: %w", err)
			}

			if _, err := tx.CreateBucket(name); err != nil {
				return fmt.Errorf("sign out: %w", err)
			}
		}

		return nil
	})
}

func put(b *bolt.Bucket, key []byte, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode auth record: %w", err)
	}

	if err := b.Put(key, raw); err != nil {
		return fmt.Errorf("store auth record: %w", err)
	}

	return nil
}

func get[T any](b *bolt.Bucket, key []byte) (T, error) {
	var v T

	raw := b.Get(key)
	if raw == nil {
		return v, access.ErrNotFound
	}

	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("decode auth record: %w", err)
	}

	return v, nil
}

// deleteIf collects the keys first, because a Bolt bucket must not change while it is read.
func deleteIf[T any](b *bolt.Bucket, match func(T) bool) error {
	var keys [][]byte

	err := b.ForEach(func(k, raw []byte) error {
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			return fmt.Errorf("decode auth record: %w", err)
		}

		if match(v) {
			keys = append(keys, bytes.Clone(k))
		}

		return nil
	})
	if err != nil {
		return err
	}

	for _, k := range keys {
		if err := b.Delete(k); err != nil {
			return fmt.Errorf("remove auth record: %w", err)
		}
	}

	return nil
}
