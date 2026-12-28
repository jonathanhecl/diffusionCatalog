package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
)

func TestReadPoolServesCatalogDuringActiveWriteTransaction(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "readpool.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open error: %v", err)
	}
	defer db.Close()

	repo := NewRepository(db, dbPath)
	defer repo.Close()

	rootID, err := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{
		Path:    tmpDir,
		Label:   "media",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertMediaRoot error: %v", err)
	}
	assetID, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RootID:    rootID,
		RelPath:   "sample.png",
		FileName:  "sample.png",
		MediaType: domain.MediaTypeImage,
		Metadata:  domain.GenerationParams{Engine: domain.EngineUnknown, PositivePrompt: "test prompt"},
	})
	if err != nil {
		t.Fatalf("UpsertAsset error: %v", err)
	}

	// Verify idempotent UpsertTag and InvalidateEmbeddingsExcept work cleanly via read fast-paths.
	t1, err := repo.UpsertTag(ctx, "cyberpunk", "style", "#2563eb")
	if err != nil {
		t.Fatalf("first UpsertTag error: %v", err)
	}
	t2, err := repo.UpsertTag(ctx, "cyberpunk", "style", "#2563eb")
	if err != nil {
		t.Fatalf("second UpsertTag error: %v", err)
	}
	if t1.ID != t2.ID {
		t.Fatalf("expected identical tag ID on idempotent upsert, got %d vs %d", t1.ID, t2.ID)
	}
	if err := repo.SaveAssetEmbedding(ctx, assetID, "embed-v1", []float32{0.1, 0.9}); err != nil {
		t.Fatalf("SaveAssetEmbedding error: %v", err)
	}
	if err := repo.InvalidateEmbeddingsExcept(ctx, "embed-v1"); err != nil {
		t.Fatalf("InvalidateEmbeddingsExcept (no-op) error: %v", err)
	}
	if has, err := repo.HasAssetEmbedding(ctx, assetID, "embed-v1"); err != nil || !has {
		t.Fatalf("expected embed-v1 to survive no-op invalidation, has=%v err=%v", has, err)
	}

	// Hold an exclusive write transaction open on the writer connection and confirm QueryCatalog still responds promptly.
	txConn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn error: %v", err)
	}
	defer txConn.Close()
	if _, err := txConn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatalf("BEGIN IMMEDIATE error: %v", err)
	}
	defer func() { _, _ = txConn.ExecContext(context.Background(), `ROLLBACK`) }()

	type queryResult struct {
		page *domain.CatalogPage
		err  error
	}
	ch := make(chan queryResult, 1)
	go func() {
		p, qErr := repo.QueryCatalog(ctx, domain.CatalogFilter{PerPage: 20})
		ch <- queryResult{page: p, err: qErr}
	}()

	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("QueryCatalog failed while write tx open: %v", res.err)
		}
		if res.page.TotalCount != 1 {
			t.Fatalf("expected TotalCount=1, got %d", res.page.TotalCount)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("QueryCatalog blocked for >= 1s while write transaction was held open")
	}

	if _, err := txConn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatalf("COMMIT error: %v", err)
	}
	// Release the single writer connection before subsequent repository writes.
	if err := txConn.Close(); err != nil {
		t.Fatalf("txConn.Close error: %v", err)
	}

	if err := repo.InvalidateEmbeddingsExcept(ctx, "embed-v2"); err != nil {
		t.Fatalf("InvalidateEmbeddingsExcept (delete) error: %v", err)
	}
	if has, err := repo.HasAssetEmbedding(ctx, assetID, "embed-v1"); err != nil || has {
		t.Fatalf("expected embed-v1 to be deleted after invalidation, has=%v err=%v", has, err)
	}
}

func TestDatabasePerformanceIndexesExist(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "indexes.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open error: %v", err)
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index'`)
	if err != nil {
		t.Fatalf("query indexes error: %v", err)
	}
	defer rows.Close()

	got := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			got[name] = true
		}
	}

	want := []string{
		"idx_assets_root_id",
		"idx_assets_media_type",
		"idx_assets_category",
		"idx_assets_file_mtime",
		"idx_assets_rating_fav",
		"idx_assets_engine",
		"idx_assets_model_name",
		"idx_asset_tags_tag_id",
		"idx_group_assets_asset_id",
		"idx_faces_asset_id",
		"idx_faces_cluster_label",
	}
	for _, idx := range want {
		if !got[idx] {
			t.Errorf("missing expected SQLite index %q", idx)
		}
	}
}
