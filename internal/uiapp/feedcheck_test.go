package uiapp

import (
	"context"
	"crypto/ed25519"
	"testing"

	"github.com/vivaui/viva/update"
)

// TestLiveFeedVerifies hits the deployed Pages feed with the real client
// (feedURL + feedPublicKey) and asserts it verifies and parses.
func TestLiveFeedVerifies(t *testing.T) {
	client, err := update.New(update.Config{
		FeedURL:    feedURL,
		App:        appID,
		Channel:    updateChannel,
		Current:    "v0.1.0",
		PublicKeys: []ed25519.PublicKey{parseFeedKey(t)},
	})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	feed, err := client.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if feed == nil {
		t.Fatal("nil feed (running version not older?)")
	}
	t.Logf("live feed OK: app=%s latest=%s assets=%d", feed.App, feed.Latest.Version, len(feed.Latest.Assets))
}

func parseFeedKey(t *testing.T) ed25519.PublicKey {
	t.Helper()
	k, err := update.ParsePublicKey(feedPublicKey)
	if err != nil {
		t.Fatalf("feedPublicKey: %v", err)
	}
	return k
}
