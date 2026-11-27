package push

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidSubscription = errors.New("invalid_push_subscription")
	ErrPushDisabled        = errors.New("push_disabled")
)

type Config struct {
	Enabled         bool   `json:"enabled"`
	PublicKey       string `json:"publicKey"`
	SubscribedCount int    `json:"subscribedCount"`
}

type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url,omitempty"`
}

type Service struct {
	db     *sql.DB
	client *http.Client
	now    func() time.Time
	mu     sync.Mutex
	allowLocal bool // test hook only
}

func New(db *sql.DB, client *http.Client) *Service {
	if client == nil {
		client = &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &Service{db: db, client: client, now: time.Now}
}

func (s *Service) ensureKeys(ctx context.Context) (pub, priv string, enabled bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var en int
	err = s.db.QueryRowContext(ctx, "SELECT vapid_public, vapid_private, enabled FROM push_config WHERE id=1").Scan(&pub, &priv, &en)
	if err == nil {
		return pub, priv, en != 0, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", false, err
	}
	pub, priv, err = GenerateVAPIDKeys()
	if err != nil {
		return "", "", false, err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO push_config(id, vapid_public, vapid_private, enabled) VALUES(1, ?, ?, 0)", pub, priv)
	return pub, priv, false, err
}

func (s *Service) Config(ctx context.Context) (Config, error) {
	pub, _, enabled, err := s.ensureKeys(ctx)
	if err != nil {
		return Config{}, err
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM push_subscriptions").Scan(&count); err != nil {
		return Config{}, err
	}
	return Config{Enabled: enabled, PublicKey: pub, SubscribedCount: count}, nil
}

func (s *Service) SetEnabled(ctx context.Context, enabled bool) (Config, error) {
	if _, _, _, err := s.ensureKeys(ctx); err != nil {
		return Config{}, err
	}
	v := 0
	if enabled {
		v = 1
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE push_config SET enabled=? WHERE id=1", v); err != nil {
		return Config{}, err
	}
	return s.Config(ctx)
}

func (s *Service) validateEndpoint(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || len(raw) > 2048 {
		return ErrInvalidSubscription
	}
	if s.allowLocal {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".ts.net") {
		return ErrInvalidSubscription
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return ErrInvalidSubscription
		}
		if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return ErrInvalidSubscription
		}
	}
	return nil
}

func (s *Service) Subscribe(ctx context.Context, sub Subscription) (Config, error) {
	if err := s.validateEndpoint(sub.Endpoint); err != nil {
		return Config{}, err
	}
	if pub, err := decodeB64url(sub.P256dh); err != nil || len(pub) != 65 || pub[0] != 0x04 {
		return Config{}, ErrInvalidSubscription
	}
	if auth, err := decodeB64url(sub.Auth); err != nil || len(auth) != 16 {
		return Config{}, ErrInvalidSubscription
	}
	if _, _, _, err := s.ensureKeys(ctx); err != nil {
		return Config{}, err
	}
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO push_subscriptions(endpoint, p256dh, auth, created_at) VALUES(?, ?, ?, ?) ON CONFLICT(endpoint) DO UPDATE SET p256dh=excluded.p256dh, auth=excluded.auth, created_at=excluded.created_at",
		sub.Endpoint, sub.P256dh, sub.Auth, s.now().UnixMilli(),
	)
	if err != nil {
		return Config{}, err
	}
	return s.SetEnabled(ctx, true)
}

func (s *Service) Unsubscribe(ctx context.Context, endpoint string) (Config, error) {
	if strings.TrimSpace(endpoint) == "" {
		return Config{}, ErrInvalidSubscription
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE endpoint=?", endpoint); err != nil {
		return Config{}, err
	}
	return s.Config(ctx)
}

// Notify sends a privacy-preserving summary push notification to all subscribed devices.
func (s *Service) Notify(ctx context.Context, msg Message) error {
	pub, priv, enabled, err := s.ensureKeys(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrPushDisabled
	}
	rows, err := s.db.QueryContext(ctx, "SELECT endpoint, p256dh, auth FROM push_subscriptions")
	if err != nil {
		return err
	}
	var subs []Subscription
	for rows.Next() {
		var sub Subscription
		if err := rows.Scan(&sub.Endpoint, &sub.P256dh, &sub.Auth); err != nil {
			rows.Close()
			return err
		}
		subs = append(subs, sub)
	}
	rows.Close()
	if len(subs) == 0 {
		return nil
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	for _, sub := range subs {
		body, err := EncryptPayload(sub.P256dh, sub.Auth, payload)
		if err != nil {
			continue
		}
		authHeader, err := SignVAPIDHeader(sub.Endpoint, "mailto:owner@raspagent.local", pub, priv, s.now())
		if err != nil {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", authHeader)
		req.Header.Set("Content-Encoding", "aes128gcm")
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("TTL", "300")
		resp, err := s.client.Do(req)
		if err != nil {
			log.Printf("Web Push delivery failed: %v", err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
			_, _ = s.db.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE endpoint=?", sub.Endpoint)
		}
	}
	return nil
}

// NotifyAsync dispatches a summary notification in the background with a bounded timeout.
func (s *Service) NotifyAsync(msg Message) {
	if s == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.Notify(ctx, msg)
	}()
}
