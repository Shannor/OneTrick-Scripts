package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	clog "github.com/Shannor/canonical-logger"
)

func TestItemDefinitionSocketsComponentDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"882778888": {
				"hash": 882778888,
				"displayProperties": {"name": "Rose", "icon": "/icons/rose.png", "hasIcon": true},
				"inventory": {"bucketTypeHash": 1498876634, "tierTypeName": "Legendary", "tierType": 5},
				"itemTypeDisplayName": "Hand Cannon",
				"itemTypeAndTierDisplayName": "Legendary Hand Cannon",
				"sockets": {
					"detail": "details",
					"socketEntries": [
						{
							"socketTypeHash": 3956125808,
							"singleInitialItemHash": 3661387068,
							"defaultVisible": true,
							"reusablePlugItems": [{"plugItemHash": 111}]
						},
						{
							"socketTypeHash": 4241085061,
							"singleInitialItemHash": 999999,
							"defaultVisible": false
						}
					],
					"intrinsicSockets": [
						{
							"plugItemHash": 3661387068,
							"socketTypeHash": 3956125808,
							"defaultVisible": true
						}
					],
					"socketCategories": [
						{
							"socketCategoryHash": 3956125808,
							"socketIndexes": [0]
						}
					]
				}
			},
			"3661387068": {
				"hash": 3661387068,
				"displayProperties": {"name": "Lightweight Frame", "icon": "/icons/lightweight.png", "hasIcon": true},
				"itemTypeDisplayName": "Intrinsic"
			}
		}`))
	}))
	defer srv.Close()

	var output bytes.Buffer
	ctx := testLoggingContext(&output)
	var manifest *Manifest
	err := clog.Run(ctx, "migration", func(ctx context.Context) error {
		var dlErr error
		manifest, dlErr = downloadManifestComponent(ctx, srv.URL, 7, "DestinyInventoryItemDefinition")
		return dlErr
	})
	if err != nil {
		t.Fatalf("downloadManifestComponent() error = %v", err)
	}

	rose, ok := manifest.InventoryItemDefinition["882778888"]
	if !ok {
		t.Fatalf("missing Rose definition in %+v", manifest.InventoryItemDefinition)
	}
	if rose.Sockets == nil {
		t.Fatal("expected Rose Sockets to be decoded")
	}
	if len(rose.Sockets.SocketEntries) != 2 ||
		rose.Sockets.SocketEntries[0].SingleInitialItemHash != 3661387068 ||
		rose.Sockets.SocketEntries[0].DefaultVisible == nil || !*rose.Sockets.SocketEntries[0].DefaultVisible ||
		rose.Sockets.SocketEntries[1].DefaultVisible == nil || *rose.Sockets.SocketEntries[1].DefaultVisible {
		t.Fatalf("unexpected SocketEntries: %+v", rose.Sockets.SocketEntries)
	}
	if len(rose.Sockets.IntrinsicSockets) != 1 ||
		rose.Sockets.IntrinsicSockets[0].PlugItemHash != 3661387068 ||
		rose.Sockets.IntrinsicSockets[0].DefaultVisible == nil || !*rose.Sockets.IntrinsicSockets[0].DefaultVisible {
		t.Fatalf("unexpected IntrinsicSockets: %+v", rose.Sockets.IntrinsicSockets)
	}
	if len(rose.Sockets.SocketCategories) != 1 ||
		rose.Sockets.SocketCategories[0].SocketCategoryHash != 3956125808 ||
		!slices.Equal(rose.Sockets.SocketCategories[0].SocketIndexes, []int{0}) {
		t.Fatalf("unexpected SocketCategories: %+v", rose.Sockets.SocketCategories)
	}

	plug, ok := manifest.InventoryItemDefinition["3661387068"]
	if !ok {
		t.Fatalf("missing Lightweight Frame plug definition")
	}
	if plug.Sockets != nil {
		t.Fatalf("expected nil Sockets for socketless plug item, got %+v", plug.Sockets)
	}
}

func TestConfigFromEnvSupportsForceFlagAndEnv(t *testing.T) {
	origArgs := os.Args
	t.Cleanup(func() { os.Args = origArgs })

	t.Run("FORCE_MIGRATION env enables Force", func(t *testing.T) {
		os.Args = []string{"migration"}
		t.Setenv("CLOUD_RUN_TASK_INDEX", "7")
		t.Setenv("FORCE_MIGRATION", "1")
		cfg, err := configFromEnv()
		if err != nil {
			t.Fatalf("configFromEnv() error = %v", err)
		}
		if cfg.taskNum != 7 || !cfg.Force {
			t.Fatalf("config = %+v, want taskNum=7 Force=true", cfg)
		}
	})

	t.Run("-force flag enables Force", func(t *testing.T) {
		os.Args = []string{"migration", "-task-index=7", "-force", "-dry-run"}
		t.Setenv("CLOUD_RUN_TASK_INDEX", "")
		t.Setenv("FORCE_MIGRATION", "")
		cfg, err := configFromEnv()
		if err != nil {
			t.Fatalf("configFromEnv() error = %v", err)
		}
		if cfg.taskNum != 7 || !cfg.Force || !cfg.DryRun {
			t.Fatalf("config = %+v, want taskNum=7 Force=true DryRun=true", cfg)
		}
	})

	t.Run("invalid FORCE_MIGRATION returns error", func(t *testing.T) {
		os.Args = []string{"migration"}
		t.Setenv("FORCE_MIGRATION", "not-an-int")
		if _, err := configFromEnv(); err == nil {
			t.Fatal("expected error for invalid FORCE_MIGRATION")
		}
	})
}

func TestPerformMigrationPersistsItemSocketsToEmulator(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST not set; skipping Firestore emulator integration test")
	}

	ctx := clog.NewContext(t.Context())
	db, err := firestore.NewClient(ctx, fmt.Sprintf("migration-sockets-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("create emulator firestore client: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	manifest := Manifest{
		InventoryItemDefinition: map[string]ItemDefinition{
			"882778888": {
				Hash:                882778888,
				ItemTypeDisplayName: "Hand Cannon",
				DisplayProperties:   ItemDisplayProperties{Name: "Rose", Icon: "/icons/rose.png", HasIcon: true},
				Inventory:           Inventory{BucketTypeHash: 1498876634, TierTypeName: "Legendary", TierType: 5},
				Sockets: &ItemSockets{
					SocketEntries: []ItemSocketEntry{
						{SocketTypeHash: 3956125808, SingleInitialItemHash: 3661387068, DefaultVisible: new(true)},
					},
					SocketCategories: []ItemSocketCategory{
						{SocketCategoryHash: 3956125808, SocketIndexes: []int{0}},
					},
				},
			},
			"3661387068": {
				Hash:                3661387068,
				ItemTypeDisplayName: "Intrinsic",
				DisplayProperties:   ItemDisplayProperties{Name: "Lightweight Frame", Icon: "/icons/lightweight.png", HasIcon: true},
			},
		},
	}

	count, err := performMigration(ctx, db, manifest, 7, false)
	if err != nil {
		t.Fatalf("performMigration() error = %v", err)
	}
	if count != 2 {
		t.Fatalf("performMigration() count = %d, want 2", count)
	}

	snap, err := db.Collection(string(ItemDefinitionCollection)).Doc("882778888").Get(ctx)
	if err != nil {
		t.Fatalf("read migrated Rose doc: %v", err)
	}
	var got ItemDefinition
	if err := snap.DataTo(&got); err != nil {
		t.Fatalf("decode migrated Rose doc: %v", err)
	}
	if got.Sockets == nil || len(got.Sockets.SocketEntries) != 1 || got.Sockets.SocketEntries[0].SingleInitialItemHash != 3661387068 ||
		len(got.Sockets.SocketCategories) != 1 || got.Sockets.SocketCategories[0].SocketCategoryHash != 3956125808 {
		t.Fatalf("unexpected persisted Rose Sockets: %+v", got.Sockets)
	}

	plugSnap, err := db.Collection(string(ItemDefinitionCollection)).Doc("3661387068").Get(ctx)
	if err != nil {
		t.Fatalf("read migrated plug doc: %v", err)
	}
	if _, hasSockets := plugSnap.Data()["sockets"]; hasSockets {
		t.Fatalf("expected socketless plug doc to omit sockets field, got %v", plugSnap.Data()["sockets"])
	}
}
