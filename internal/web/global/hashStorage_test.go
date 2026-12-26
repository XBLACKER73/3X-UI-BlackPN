package global

import (
	"testing"
	"time"
)

func TestHashStorageGetValueExpiresOnLookup(t *testing.T) {
	storage := NewHashStorage(time.Minute)
	expiredHash := storage.SaveHash("expired query")
	freshHash := storage.SaveHash("fresh query")

	if got, ok := storage.GetValue(expiredHash); !ok || got != "expired query" {
		t.Fatalf("GetValue before expiry = (%q, %v), want (%q, true)", got, ok, "expired query")
	}

	storage.Lock()
	entry := storage.Data[expiredHash]
	entry.Timestamp = time.Now().Add(-2 * time.Minute)
	storage.Data[expiredHash] = entry
	storage.Unlock()

	if got, ok := storage.GetValue(expiredHash); ok || got != "" {
		t.Fatalf("GetValue after expiry = (%q, %v), want (\"\", false)", got, ok)
	}

	storage.RLock()
	_, stillStored := storage.Data[expiredHash]
	storage.RUnlock()
	if stillStored {
		t.Fatal("expired hash remained in storage after lookup")
	}
	if got, ok := storage.GetValue(freshHash); !ok || got != "fresh query" {
		t.Fatalf("GetValue for fresh hash = (%q, %v), want (%q, true)", got, ok, "fresh query")
	}
}
