package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/storage/sqlite"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/vision"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
	"github.com/jonathanhecl/diffusionCatalog/internal/usecase"
)

func TestPageURL(t *testing.T) {
	tests := []struct {
		name     string
		filter   domain.CatalogFilter
		page     int
		contains []string
	}{
		{
			name:   "basic page 2",
			filter: domain.CatalogFilter{},
			page:   2,
			contains: []string{
				"page=2",
			},
		},
		{
			name: "preserves all query filters",
			filter: domain.CatalogFilter{
				Query:         "cyberpunk warrior",
				Trigger:       "kaelen7",
				RootID:        3,
				Category:      "Characters",
				Subcategory:   "Concept",
				MinRating:     8,
				FavoritesOnly: true,
				Engine:        "Flux",
				ModelName:     "flux1-dev.safetensors",
				MediaType:     "image",
				GroupID:       5,
				TagNames:      []string{"cyberpunk", "neon"},
				FaceMode:      true,
				SortBy:        "rating",
				PerPage:       100,
			},
			page: 4,
			contains: []string{
				"page=4",
				"per_page=100",
				"q=cyberpunk+warrior",
				"trigger=kaelen7",
				"root_id=3",
				"category=Characters",
				"subcategory=Concept",
				"min_rating=8",
				"favorites=1",
				"engine=Flux",
				"model=flux1-dev.safetensors",
				"media_type=image",
				"group_id=5",
				"tag=cyberpunk",
				"tag=neon",
				"face_mode=1",
				"sort=rating",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := pageURL(tt.filter, tt.page)
			for _, exp := range tt.contains {
				if !strings.Contains(url, exp) {
					t.Errorf("pageURL() = %q, expected to contain %q", url, exp)
				}
			}
		})
	}
}

func TestSortURL(t *testing.T) {
	filter := domain.CatalogFilter{
		Query:   "portrait",
		SortBy:  "rating",
		Page:    5,
		PerPage: 25,
	}

	url := sortURL(filter, "favorites")
	if !strings.Contains(url, "sort=favorites") {
		t.Errorf("sortURL() expected sort=favorites, got %q", url)
	}
	if !strings.Contains(url, "page=1") {
		t.Errorf("sortURL() expected page to reset to 1, got %q", url)
	}
	if !strings.Contains(url, "q=portrait") {
		t.Errorf("sortURL() expected query filter to be retained, got %q", url)
	}
}

func TestAssetDetailURL(t *testing.T) {
	filter := domain.CatalogFilter{
		Query: "scifi",
		Page:  3,
	}
	url := assetDetailURL(filter, 42)
	if !strings.Contains(url, "asset_id=42") {
		t.Errorf("assetDetailURL() expected asset_id=42, got %q", url)
	}
	if !strings.Contains(url, "page=3") {
		t.Errorf("assetDetailURL() expected page=3, got %q", url)
	}
}

func TestPaginationList(t *testing.T) {
	t.Run("single page returns nil", func(t *testing.T) {
		items := paginationList(1, 1)
		if len(items) != 0 {
			t.Errorf("expected 0 items for total=1, got %d", len(items))
		}
	})

	t.Run("small total 3 pages", func(t *testing.T) {
		items := paginationList(2, 3)
		if len(items) != 3 {
			t.Fatalf("expected 3 items, got %d", len(items))
		}
		if items[0].Page != 1 || items[1].Page != 2 || items[2].Page != 3 {
			t.Errorf("unexpected pages: %+v", items)
		}
		if !items[1].IsActive {
			t.Errorf("expected page 2 to be active")
		}
	})

	t.Run("large total 15 pages current 1", func(t *testing.T) {
		items := paginationList(1, 15)
		// Should include 1, 2, 3, 4, 5, gap, 15
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		expected := []string{"1", "2", "3", "4", "5", "…", "15"}
		if len(labels) != len(expected) {
			t.Fatalf("expected %v, got %v", expected, labels)
		}
		for i := range expected {
			if labels[i] != expected[i] {
				t.Errorf("at index %d expected %q, got %q", i, expected[i], labels[i])
			}
		}
		if !items[0].IsActive {
			t.Errorf("expected page 1 to be active")
		}
	})

	t.Run("large total 15 pages current 8", func(t *testing.T) {
		items := paginationList(8, 15)
		// Should include 1, gap, 6, 7, 8, 9, 10, gap, 15
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		expected := []string{"1", "…", "6", "7", "8", "9", "10", "…", "15"}
		if len(labels) != len(expected) {
			t.Fatalf("expected %v, got %v", expected, labels)
		}
		for i := range expected {
			if labels[i] != expected[i] {
				t.Errorf("at index %d expected %q, got %q", i, expected[i], labels[i])
			}
		}
	})

	t.Run("large total 15 pages current 15", func(t *testing.T) {
		items := paginationList(15, 15)
		// Should include 1, gap, 11, 12, 13, 14, 15
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		expected := []string{"1", "…", "11", "12", "13", "14", "15"}
		if len(labels) != len(expected) {
			t.Fatalf("expected %v, got %v", expected, labels)
		}
		for i := range expected {
			if labels[i] != expected[i] {
				t.Errorf("at index %d expected %q, got %q", i, expected[i], labels[i])
			}
		}
		if !items[len(items)-1].IsActive {
			t.Errorf("expected last item to be active")
		}
	})
}

func TestParseCatalogFilter(t *testing.T) {
	req := httptest.NewRequest("GET", "/?page=3&per_page=25&q=robot&tag=scifi&tag=mecha&face_mode=1&sort=rating", nil)
	f := parseCatalogFilter(req)
	if f.Page != 3 {
		t.Errorf("expected Page 3, got %d", f.Page)
	}
	if f.PerPage != 25 {
		t.Errorf("expected PerPage 25, got %d", f.PerPage)
	}
	if f.Query != "robot" {
		t.Errorf("expected Query robot, got %q", f.Query)
	}
	if len(f.TagNames) != 2 || f.TagNames[0] != "scifi" || f.TagNames[1] != "mecha" {
		t.Errorf("expected TagNames [scifi, mecha], got %v", f.TagNames)
	}
	if !f.FaceMode {
		t.Errorf("expected FaceMode true")
	}
	if f.SortBy != "rating" {
		t.Errorf("expected SortBy rating, got %q", f.SortBy)
	}
}

func TestDirectorTabRendering(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}

	req := httptest.NewRequest("GET", "/?tab=director", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("expected HTTP 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "director-container") {
		t.Errorf("expected body to contain director-container, got:\n%s", body[:min(len(body), 500)])
	}
	if !strings.Contains(body, "director3dMount") {
		t.Errorf("expected body to contain director3dMount 3D viewport element")
	}
	if !strings.Contains(body, `type="importmap"`) || !strings.Contains(body, "/static/js/director3d/director3d.js") {
		t.Errorf("expected body to contain Three.js importmap and director3d.js module script")
	}
	if !strings.Contains(body, "ARTICULATED CHARACTERS") {
		t.Errorf("expected body to contain character palette")
	}
	if !strings.Contains(body, "charCustomizationPanel") {
		t.Errorf("expected body to contain charCustomizationPanel")
	}
	if !strings.Contains(body, "charPoseInput") || !strings.Contains(body, "charAnatomySelect") || !strings.Contains(body, "charExpressionSelect") {
		t.Errorf("expected body to contain character pose input, anatomy select, and expression select")
	}
	if !strings.Contains(body, "btnRandomizeChar") || !strings.Contains(body, "Random Look") {
		t.Errorf("expected body to contain character randomize button")
	}
	if !strings.Contains(body, "East Asian heritage") || !strings.Contains(body, "African heritage") {
		t.Errorf("expected body to contain ethnicity and complexion presets")
	}
	if !strings.Contains(body, "Double Space Buns") || !strings.Contains(body, "Double Ponytail") ||
		!strings.Contains(body, "Messy High Bun") || !strings.Contains(body, "Punk Spiked Mohawk") ||
		!strings.Contains(body, "Textured Pixie Cut") {
		t.Errorf("expected body to contain buns, double ponytail, and punk hairstyles")
	}
	if !strings.Contains(body, "charHairSelect") || !strings.Contains(body, "charClothingSelect") ||
		!strings.Contains(body, "charFeaturesSelect") || !strings.Contains(body, "charDetailsSelect") {
		t.Errorf("expected body to contain character hair, clothing, features, and details preset selects")
	}
	if !strings.Contains(body, "Firefighter Gear") || !strings.Contains(body, "Floral Summer Sundress") ||
		!strings.Contains(body, "Denim Miniskirt") || !strings.Contains(body, "Fast-Food Crew Uniform") {
		t.Errorf("expected body to contain rich professional, formal, and feminine clothing presets")
	}
	if !strings.Contains(body, "charLookingAtSelect") || !strings.Contains(body, "btnModePose") || !strings.Contains(body, "btnToggleTranslucent") {
		t.Errorf("expected body to contain Looking At gaze selector, Pose/IK mode toggle, and Translucent toggle")
	}
	if !strings.Contains(body, `data-ratio="4:3"`) || !strings.Contains(body, `data-ratio="3:4"`) {
		t.Errorf("expected body to contain 4:3 and 3:4 aspect ratio buttons")
	}
	if !strings.Contains(body, `id="camLensSelect"`) || !strings.Contains(body, `id="camRollSlider"`) || !strings.Contains(body, `data-cam-preset="high"`) {
		t.Errorf("expected body to contain 3D camera lens, Dutch tilt, and preset controls")
	}
	if !strings.Contains(body, "propSpecificTypeInput") || !strings.Contains(body, "propLabelInput") || !strings.Contains(body, "propDescInput") {
		t.Errorf("expected body to contain propSpecificTypeInput, propLabelInput, and propDescInput for customizable props")
	}
	// Unified Person & Quadruped palette buttons; legacy specific character/animal buttons removed
	if !strings.Contains(body, `data-subtype="person"`) || !strings.Contains(body, `data-subtype="quadruped"`) {
		t.Errorf("expected body to contain unified person and quadruped palette buttons")
	}
	for _, removedSub := range []string{`data-subtype="male"`, `data-subtype="female"`, `data-subtype="child"`, `data-subtype="dog"`, `data-subtype="horse"`, `data-subtype="cat"`} {
		if strings.Contains(body, removedSub) {
			t.Errorf("expected legacy character/quadruped palette button %s to be removed", removedSub)
		}
	}
	// Character identity (gender, stature including dwarf/gnome) & quadruped species inspector controls
	for _, idCtrl := range []string{`id="personIdentityGroup"`, `data-gender="male"`, `data-gender="female"`, `data-gender="androgynous"`, `data-stature="dwarf"`, `data-stature="child"`, `data-stature="tall"`, `data-stature="giant"`, `id="quadrupedSpeciesGroup"`, `id="charSpeciesInput"`} {
		if !strings.Contains(body, idCtrl) {
			t.Errorf("expected body to contain character/quadruped inspector control %s", idCtrl)
		}
	}
	// Generic function-based prop palette categories; cluttered specific prop buttons removed
	for _, propCat := range []string{`data-subtype="vehicle"`, `data-subtype="architecture"`, `data-subtype="furniture"`, `data-subtype="nature"`, `data-subtype="object"`, `data-subtype="marker"`} {
		if !strings.Contains(body, propCat) {
			t.Errorf("expected body to contain generic functional prop category %s", propCat)
		}
	}
	for _, removedProp := range []string{`data-subtype="car"`, `data-subtype="sofa"`, `data-subtype="chair"`, `data-subtype="table"`, `data-subtype="bed"`, `data-subtype="tree"`, `data-subtype="streetlight"`, `data-subtype="circle"`} {
		if strings.Contains(body, removedProp) {
			t.Errorf("expected legacy specific prop palette button %s to be removed", removedProp)
		}
	}
	// Empty default scene & real 3D camera/transform controls
	if !strings.Contains(body, `id="emptyScene3dHint"`) {
		t.Errorf("expected body to contain emptyScene3dHint overlay for empty default 3D scene")
	}
	if strings.Contains(body, `"Studio Sofa"`) || strings.Contains(body, `"Warm Key Light"`) {
		t.Errorf("expected hardcoded default scene elements to be removed so canvas starts empty")
	}
	for _, ctrl := range []string{`id="elColorPicker"`, `id="propPosX"`, `id="propPosY"`, `id="propPosZ"`, `id="btnSnapGround"`, `id="btnToggleIK"`, `id="fkJointControlGroup"`, `id="propFramingBadge"`, `id="cameraTelemetryPill"`} {
		if !strings.Contains(body, ctrl) {
			t.Errorf("expected body to contain 3D inspector/viewport control %s", ctrl)
		}
	}
	if strings.Contains(body, `data-subtype="mannequin"`) {
		t.Errorf("expected OpenPose mannequin button to be removed from palette")
	}
	if !strings.Contains(body, "sceneEnvironmentBar") || !strings.Contains(body, "sceneEnvironmentInput") || !strings.Contains(body, "sceneTimeOfDayInput") {
		t.Errorf("expected body to contain scene environment bar, environment input, and time of day input")
	}
	if !strings.Contains(body, "Hospital Emergency Room") || !strings.Contains(body, "Auto Repair Garage") ||
		!strings.Contains(body, "Wedding Banquet Hall") || !strings.Contains(body, "Suspension Steel Bridge") {
		t.Errorf("expected body to contain indoor and outdoor environment location presets")
	}
	if !strings.Contains(body, "Golden Hour / Sunset Glow") || !strings.Contains(body, "Deep Night &amp; Moonlight") {
		t.Errorf("expected body to contain time of day and atmosphere presets")
	}
	if !strings.Contains(body, `data-env-type="indoor"`) || !strings.Contains(body, `data-env-type="outdoor"`) || !strings.Contains(body, "btnRandomizeEnvironment") {
		t.Errorf("expected body to contain indoor/outdoor filter buttons and randomize environment button")
	}
	if !strings.Contains(body, `data-random-target="pose"`) || !strings.Contains(body, `data-random-target="anatomy"`) ||
		!strings.Contains(body, `data-random-target="expression"`) || !strings.Contains(body, `data-random-target="hair"`) ||
		!strings.Contains(body, `data-random-target="clothing"`) || !strings.Contains(body, `data-random-target="details"`) ||
		!strings.Contains(body, `data-random-target="environment"`) || !strings.Contains(body, `data-random-target="timeOfDay"`) {
		t.Errorf("expected body to contain individual random buttons for each character and environment field")
	}
	if !strings.Contains(body, "aspect-btn") {
		t.Errorf("expected body to contain aspect ratio buttons")
	}
	if strings.Contains(body, `Search prompts, trigger words, checkpoints`) {
		t.Errorf("director tab should not render the catalog search grid!")
	}
}

func TestDirectorSavedLegacyCompositionRendering(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	_ = os.MkdirAll(mediaDir, 0755)
	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}

	// Save a legacy saved composition (male, dog, car, sofa) via HTTP API
	legacySceneJSON := `{"aspectRatio":"16:9","canvasWidth":1280,"canvasHeight":720,"perspective":"front","environmentType":"outdoor","environment":"cobblestone town square","timeOfDay":"golden hour","directorNote":"35mm anamorphic","elements":[{"id":"c1","type":"character","subtype":"male","name":"Knight","x":300,"y":200,"scale":1.3},{"id":"q1","type":"character","subtype":"dog","name":"Hound","x":500,"y":360,"scale":0.9},{"id":"p1","type":"prop","subtype":"car","label":"Vintage Roadster","x":760,"y":340,"scale":0.7}]}`
	savePayload, _ := json.Marshal(map[string]any{
		"name":          "Legacy Medieval Road",
		"description":   "Saved legacy composition",
		"scene_json":    legacySceneJSON,
		"prompt_output": "A knight and hound beside a vintage roadster in golden hour.",
	})

	reqSave := httptest.NewRequest("POST", "/admin/compositions/save", bytes.NewReader(savePayload))
	reqSave.Header.Set("Content-Type", "application/json")
	recSave := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recSave, reqSave)

	if recSave.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 saving composition, got %d: %s", recSave.Code, recSave.Body.String())
	}
	var saveResp struct {
		Status string `json:"status"`
		ID     int64  `json:"id"`
	}
	if err := json.Unmarshal(recSave.Body.Bytes(), &saveResp); err != nil || saveResp.ID <= 0 {
		t.Fatalf("expected valid saved composition id, got %v (err=%v)", recSave.Body.String(), err)
	}

	// Load GET /?tab=director&composition_id=<id> and verify full HTML + inspector + script render without truncation
	reqLoad := httptest.NewRequest("GET", fmt.Sprintf("/?tab=director&composition_id=%d", saveResp.ID), nil)
	recLoad := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recLoad, reqLoad)

	if recLoad.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 loading saved composition, got %d", recLoad.Code)
	}

	body := recLoad.Body.String()
	for _, mustContain := range []string{
		"Legacy Medieval Road",
		"A knight and hound beside a vintage roadster in golden hour.",
		`id="elementPropertiesBar"`,
		`id="director3dMount"`,
		`id="personIdentityGroup"`,
		`id="quadrupedSpeciesGroup"`,
		`id="propSpecificTypeInput"`,
		`window.__DIRECTOR_INIT__`,
		`/static/js/director3d/director3d.js`,
		`</html>`,
	} {
		if !strings.Contains(body, mustContain) {
			t.Errorf("expected saved composition director page to contain %q (template may have aborted mid-page)", mustContain)
		}
	}
}

func TestSafeImageDataURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "valid png data url",
			raw:  "data:image/png;base64,iVBORw0KGgo=",
			want: "data:image/png;base64,iVBORw0KGgo=",
		},
		{
			name: "valid jpeg data url",
			raw:  "data:image/jpeg;base64,/9j/4AAQSkZJRg==",
			want: "data:image/jpeg;base64,/9j/4AAQSkZJRg==",
		},
		{
			name: "valid jpg data url",
			raw:  "data:image/jpg;base64,AAAA",
			want: "data:image/jpg;base64,AAAA",
		},
		{
			name: "valid webp data url",
			raw:  "data:image/webp;base64,UklGRh4=",
			want: "data:image/webp;base64,UklGRh4=",
		},
		{
			name: "valid gif data url",
			raw:  "data:image/gif;base64,R0lGODlh",
			want: "data:image/gif;base64,R0lGODlh",
		},
		{
			name: "mixed case prefix and surrounding whitespace",
			raw:  "  DATA:IMAGE/PNG;BASE64,iVBORw0KGgo=\n",
			want: "DATA:IMAGE/PNG;BASE64,iVBORw0KGgo=",
		},
		{
			name: "empty string",
			raw:  "",
			want: "",
		},
		{
			name: "reject svg data url",
			raw:  "data:image/svg+xml;base64,PHN2Zy8+",
			want: "",
		},
		{
			name: "reject javascript url",
			raw:  "javascript:alert(1)",
			want: "",
		},
		{
			name: "reject external https url",
			raw:  "https://example.com/a.png",
			want: "",
		},
		{
			name: "reject empty base64 payload",
			raw:  "data:image/png;base64,",
			want: "",
		},
		{
			name: "reject whitespace-only base64 payload",
			raw:  "data:image/png;base64,   \n\t",
			want: "",
		},
		{
			name: "reject invalid characters and attribute injection",
			raw:  `data:image/png;base64,abc"onerror=alert(1)`,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := string(safeImageDataURL(tt.raw))
			if got != tt.want {
				t.Errorf("safeImageDataURL(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestDirectorSavedCompositionsPreviewAndListAPI(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	_ = os.MkdirAll(mediaDir, 0o755)
	_ = os.MkdirAll(cacheDir, 0o755)

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, err := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	if err != nil {
		t.Fatalf("failed to init auth service: %v", err)
	}
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}

	// Empty list returns JSON [] (not null) with Cache-Control: no-store.
	reqEmpty := httptest.NewRequest("GET", "/api/compositions", nil)
	recEmpty := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("expected 200 for empty /api/compositions, got %d", recEmpty.Code)
	}
	if gotCC := recEmpty.Header().Get("Cache-Control"); gotCC != "no-store" {
		t.Errorf("expected Cache-Control=no-store, got %q", gotCC)
	}
	if gotBody := strings.TrimSpace(recEmpty.Body.String()); gotBody != "[]" {
		t.Errorf("expected empty JSON array [], got %q", gotBody)
	}

	validThumb := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	saveComp := func(name, thumb string) int64 {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"name":           name,
			"description":    "test scene",
			"scene_json":     `{"aspectRatio":"4:3","canvasWidth":1024,"canvasHeight":768,"elements":[]}`,
			"thumbnail_data": thumb,
			"prompt_output":  "prompt",
		})
		req := httptest.NewRequest("POST", "/admin/compositions/save", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("save composition %q failed with %d: %s", name, rec.Code, rec.Body.String())
		}
		var resp struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.ID <= 0 {
			t.Fatalf("invalid save response for %q: %s (err=%v)", name, rec.Body.String(), err)
		}
		return resp.ID
	}

	pngID := saveComp("PNG Preview Scene", validThumb)

	reqDir := httptest.NewRequest("GET", "/?tab=director", nil)
	recDir := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDir, reqDir)
	if recDir.Code != http.StatusOK {
		t.Fatalf("expected 200 on director tab, got %d", recDir.Code)
	}
	body := recDir.Body.String()
	if strings.Contains(body, "#ZgotmplZ") {
		t.Errorf("director HTML contains sanitized #ZgotmplZ placeholder")
	}
	wantImgSrc := `src="` + validThumb + `"`
	if !strings.Contains(body, wantImgSrc) {
		t.Errorf("expected director HTML to contain %s", wantImgSrc)
	}
	for _, token := range []string{
		`id="savedScenesCount">1<`,
		`id="scenesModalList"`,
		`/static/js/director3d/director3d.js`,
	} {
		if !strings.Contains(body, token) {
			t.Errorf("expected director HTML to contain %q", token)
		}
	}

	unsafeSVG := "data:image/svg+xml;base64,PHN2Zy8+"
	svgID := saveComp("Unsafe SVG Scene", unsafeSVG)

	reqDir2 := httptest.NewRequest("GET", "/?tab=director", nil)
	recDir2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDir2, reqDir2)
	body2 := recDir2.Body.String()
	if strings.Contains(body2, "#ZgotmplZ") {
		t.Errorf("director HTML contains #ZgotmplZ after saving unsafe SVG thumbnail")
	}
	if strings.Contains(body2, `src="`+unsafeSVG+`"`) {
		t.Errorf("director HTML must not render unsafe SVG data URL in img src")
	}

	// Verify /api/compositions lists both saved compositions with thumbnail_data.
	reqList := httptest.NewRequest("GET", "/api/compositions", nil)
	recList := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recList, reqList)
	var comps []domain.StudioComposition
	if err := json.Unmarshal(recList.Body.Bytes(), &comps); err != nil {
		t.Fatalf("decode /api/compositions: %v", err)
	}
	if len(comps) != 2 {
		t.Fatalf("expected 2 compositions from API, got %d", len(comps))
	}

	// Delete one composition and confirm /api/compositions reflects removal immediately.
	delPayload, _ := json.Marshal(map[string]any{"id": svgID})
	reqDel := httptest.NewRequest("POST", "/admin/compositions/delete", bytes.NewReader(delPayload))
	reqDel.Header.Set("Content-Type", "application/json")
	recDel := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete composition failed with %d: %s", recDel.Code, recDel.Body.String())
	}

	reqListAfter := httptest.NewRequest("GET", "/api/compositions", nil)
	recListAfter := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recListAfter, reqListAfter)
	var compsAfter []domain.StudioComposition
	if err := json.Unmarshal(recListAfter.Body.Bytes(), &compsAfter); err != nil {
		t.Fatalf("decode /api/compositions after delete: %v", err)
	}
	if len(compsAfter) != 1 || compsAfter[0].ID != pngID {
		t.Fatalf("expected only composition %d after delete, got %+v", pngID, compsAfter)
	}
}

func TestDeleteAssetEndpoint(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	_ = os.MkdirAll(mediaDir, 0755)
	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}

	// Create test file on disk
	filePath := filepath.Join(mediaDir, "test_render.png")
	if err := os.WriteFile(filePath, []byte("fake image bytes"), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	assetID, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RelPath:   "test_render.png",
		FileName:  "test_render.png",
		FileHash:  "11223344",
		MediaType: domain.MediaTypeImage,
		Width:     512,
		Height:    512,
	})
	if err != nil || assetID <= 0 {
		t.Fatalf("failed to upsert asset: %v", err)
	}

	// 1. Issue POST /admin/assets/delete
	form := url.Values{}
	form.Set("asset_id", strconv.FormatInt(assetID, 10))
	form.Set("return_url", "/?notice=Media+deleted+successfully")

	req := httptest.NewRequest("POST", "/admin/assets/delete", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()

	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != 303 {
		t.Errorf("expected HTTP 303 SeeOther redirect, got %d", rec.Code)
	}

	// 2. Verify file is gone from disk
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Errorf("expected file to be deleted from disk")
	}

	// 3. Verify record is gone from DB
	retrieved, err := repo.GetAssetByID(ctx, assetID)
	if err == nil && retrieved != nil {
		t.Errorf("expected asset to be removed from DB")
	}
}

func TestCleanModelName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			input:    "/mnt/resources/Default/urn:air:ltx2:diffusion_model:huggingface:Kijal%2FLTX2.3_comfy@main%2Fdiffusion_models%2Fltx-2.3-22b-dev_transformer_only_fp8_scaled.safetensors",
			expected: "ltx-2.3-22b-dev_transformer_only_fp8_scaled.safetensors",
		},
		{
			input:    "C:\\AI\\models\\Stable-diffusion\\sd_xl_base_1.0.safetensors",
			expected: "sd_xl_base_1.0.safetensors",
		},
		{
			input:    "https://huggingface.co/repo/model/resolve/main/flux1-dev.safetensors",
			expected: "flux1-dev.safetensors",
		},
		{
			input:    "urn:air:sdxl:checkpoint:civitai:101055@128078",
			expected: "101055@128078",
		},
		{
			input:    "v1-5-pruned-emaonly",
			expected: "v1-5-pruned-emaonly",
		},
		{
			input:    "",
			expected: "Unknown",
		},
	}

	for _, tc := range tests {
		actual := cleanModelName(tc.input)
		if actual != tc.expected {
			t.Errorf("cleanModelName(%q) = %q, expected %q", tc.input, actual, tc.expected)
		}
	}
}

func TestRecentPromptsStudioRendering(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)

	// Save a generated prompt with SceneDirection
	_, err = repo.SaveGeneratedPrompt(ctx, &domain.GeneratedPrompt{
		TargetProfileSlug: "flux",
		SceneDirection:    "cyberpunk street at twilight with neon rain",
		OutputPrompt:      "A highly detailed photograph of a cyberpunk street at twilight, reflective puddles",
		Provider:          domain.ProviderOllama,
		ModelName:         "gemma3:12b",
	})
	if err != nil {
		t.Fatalf("failed to save generated prompt: %v", err)
	}

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}

	req := httptest.NewRequest("GET", "/?tab=studio", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("expected HTTP 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "Recent Generated Prompts") {
		t.Errorf("expected body to contain 'Recent Generated Prompts'")
	}
	if !strings.Contains(body, "cyberpunk street at twilight with neon rain") {
		t.Errorf("expected body to display input concept text")
	}
	if !strings.Contains(body, "A highly detailed photograph of a cyberpunk street at twilight") {
		t.Errorf("expected body to display output prompt text")
	}
	if !strings.Contains(body, "btn-copy-recent") {
		t.Errorf("expected copy button for recent prompt")
	}
	if !strings.Contains(body, "clearSessionPromptHistory") {
		t.Errorf("expected clearSessionPromptHistory handler")
	}

	// Verify Scene Director also renders the shared history panel with the same prompt
	reqDir := httptest.NewRequest("GET", "/?tab=director", nil)
	recDir := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDir, reqDir)
	if recDir.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on director tab, got %d", recDir.Code)
	}
	dirBody := recDir.Body.String()
	for _, want := range []string{
		"Recent Generated Prompts",
		"clearSessionPromptHistory",
		"A highly detailed photograph of a cyberpunk street at twilight",
	} {
		if !strings.Contains(dirBody, want) {
			t.Errorf("expected director tab to contain %q", want)
		}
	}

	// Verify opening Prompt Studio with an asset_id (Image-to-Prompt) still displays
	// global prompts generated without that asset_id (text-to-prompt / Scene Director).
	assetID, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RelPath:   "sample_img.png",
		FileName:  "sample_img.png",
		MediaType: domain.MediaTypeImage,
		RootLabel: "media",
	})
	if err != nil {
		t.Fatalf("failed to seed asset: %v", err)
	}
	_, err = repo.SaveGeneratedPrompt(ctx, &domain.GeneratedPrompt{
		AssetID:           &assetID,
		TargetProfileSlug: "flux",
		SceneDirection:    "asset remix hint",
		OutputPrompt:      "Asset-specific remix prompt output",
		Provider:          domain.ProviderOllama,
		ModelName:         "llava:latest",
		DurationSec:       2.4,
	})
	if err != nil {
		t.Fatalf("failed to save asset prompt: %v", err)
	}

	reqAssetStudio := httptest.NewRequest("GET", fmt.Sprintf("/?tab=studio&asset_id=%d", assetID), nil)
	recAssetStudio := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAssetStudio, reqAssetStudio)
	if recAssetStudio.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on studio asset view, got %d", recAssetStudio.Code)
	}
	assetStudioBody := recAssetStudio.Body.String()
	if !strings.Contains(assetStudioBody, "A highly detailed photograph of a cyberpunk street at twilight") {
		t.Errorf("expected studio asset view to show global non-asset prompt history")
	}
	if !strings.Contains(assetStudioBody, "Asset-specific remix prompt output") {
		t.Errorf("expected studio asset view to show asset prompt history")
	}

	// Verify GET /api/prompts/history returns both prompts newest-first
	reqAPI := httptest.NewRequest("GET", "/api/prompts/history?limit=10", nil)
	recAPI := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAPI, reqAPI)
	if recAPI.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on /api/prompts/history, got %d", recAPI.Code)
	}
	var apiItems []struct {
		AssetID     int64   `json:"asset_id"`
		Target      string  `json:"target"`
		Input       string  `json:"input"`
		Output      string  `json:"output"`
		Provider    string  `json:"provider"`
		Model       string  `json:"model"`
		DurationSec float64 `json:"duration_sec"`
		CreatedAt   string  `json:"created_at"`
	}
	if err := json.Unmarshal(recAPI.Body.Bytes(), &apiItems); err != nil {
		t.Fatalf("failed to unmarshal /api/prompts/history JSON: %v", err)
	}
	if len(apiItems) != 2 {
		t.Fatalf("expected 2 items in /api/prompts/history, got %d", len(apiItems))
	}
	if apiItems[0].Output != "Asset-specific remix prompt output" || apiItems[0].AssetID != assetID {
		t.Errorf("expected newest item to be asset prompt with asset_id=%d, got %+v", assetID, apiItems[0])
	}
	if apiItems[1].Output != "A highly detailed photograph of a cyberpunk street at twilight, reflective puddles" || apiItems[1].AssetID != 0 {
		t.Errorf("expected second item to be global text prompt with asset_id=0, got %+v", apiItems[1])
	}

	// Verify clearing returns empty JSON array []
	reqClear := httptest.NewRequest("POST", "/admin/prompts/clear", strings.NewReader("all=1"))
	reqClear.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqClear.Header.Set("Accept", "application/json")
	recClear := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recClear, reqClear)
	if recClear.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on clear, got %d", recClear.Code)
	}
	reqAPIAfter := httptest.NewRequest("GET", "/api/prompts/history", nil)
	recAPIAfter := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAPIAfter, reqAPIAfter)
	if strings.TrimSpace(recAPIAfter.Body.String()) != "[]" {
		t.Errorf("expected empty JSON array [] after clear, got %q", recAPIAfter.Body.String())
	}
}

func TestAPIAIStatusEndpoint(t *testing.T) {
	ctx := context.Background()
	mediaDir := t.TempDir()
	cacheDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test_api.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}

	req := httptest.NewRequest("GET", "/api/v1/ai-status", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("expected application/json content-type, got %s", ct)
	}

	var status usecase.AIBackendStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("failed to parse json response: %v", err)
	}

	// Test with refresh parameter
	reqRefresh := httptest.NewRequest("GET", "/api/v1/ai-status?refresh=1", nil)
	recRefresh := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRefresh, reqRefresh)
	if recRefresh.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on refresh, got %d", recRefresh.Code)
	}
	var refreshedStatus usecase.AIBackendStatus
	if err := json.Unmarshal(recRefresh.Body.Bytes(), &refreshedStatus); err != nil {
		t.Fatalf("failed to parse refresh json response: %v", err)
	}
	if !refreshedStatus.Checked {
		t.Errorf("expected refreshed status Checked=true")
	}

	// Verify opening Catalog does NOT force-probe AI backends on load, while AI tabs use non-blocking refresh(false)
	_, _ = repo.UpsertMediaRoot(ctx, &domain.MediaRoot{Path: mediaDir, Label: "main_media", Enabled: true})
	_, _ = repo.CreateGroup(ctx, &domain.Group{Name: "Test Collection", Category: "Collection"})
	_, _ = repo.UpsertDefaultCategory(ctx, &domain.DefaultCategory{Name: "Portraits", Facet: "category", Color: "#2563eb"})

	reqHome := httptest.NewRequest("GET", "/", nil)
	recHome := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recHome, reqHome)
	if recHome.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on home, got %d", recHome.Code)
	}
	homeBody := recHome.Body.String()
	if strings.Contains(homeBody, "setTimeout(function() { window.refreshAIStatusAsync(true); }, 100)") {
		t.Errorf("did not expect Catalog load to force-probe AI backends with refreshAIStatusAsync(true)")
	}
	if !strings.Contains(homeBody, "window.refreshAIStatusAsync(false)") {
		t.Errorf("expected AI tabs to use non-blocking window.refreshAIStatusAsync(false)")
	}
	if !strings.Contains(homeBody, "var activeTab = 'catalog';") {
		t.Errorf("expected activeTab to be 'catalog' on root")
	}

	// Verify tab-scoped loading keeps topbar counts and settings categories intact on director & settings tabs
	for _, tc := range []struct {
		name     string
		url      string
		wantText []string
	}{
		{
			name:     "settings tab",
			url:      "/?tab=settings&section=categories",
			wantText: []string{"var activeTab = 'settings';", "Rescan (1)", "Portraits", "class=\"tab-badge\">1</span>"},
		},
		{
			name:     "director tab",
			url:      "/?tab=director",
			wantText: []string{"var activeTab = 'director';", "Rescan (1)", "class=\"tab-badge\">1</span>"},
		},
		{
			name:     "studio tab",
			url:      "/?tab=studio",
			wantText: []string{"var activeTab = 'studio';", "Rescan (1)", "class=\"tab-badge\">1</span>"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.url, nil)
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d", tc.url, rec.Code)
			}
			body := rec.Body.String()
			for _, want := range tc.wantText {
				if !strings.Contains(body, want) {
					t.Errorf("GET %s missing expected content %q", tc.url, want)
				}
			}
		})
	}
}

func TestClearPromptsEndpoint(t *testing.T) {
	ctx := context.Background()
	mediaDir := t.TempDir()
	cacheDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test_prompts.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)

	// Insert a prompt into DB
	_, err = repo.SaveGeneratedPrompt(ctx, &domain.GeneratedPrompt{
		TargetProfileSlug: "flux",
		SceneDirection:    "sample concept",
		OutputPrompt:      "generated prompt output",
		Provider:          domain.ProviderOllama,
		ModelName:         "llama3:latest",
	})
	if err != nil {
		t.Fatalf("failed to save generated prompt: %v", err)
	}

	historyBefore, _ := catalogSvc.ListGeneratedPrompts(ctx, 0, 10)
	if len(historyBefore) != 1 {
		t.Fatalf("expected 1 prompt in history, got %d", len(historyBefore))
	}

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}

	// Call POST /admin/prompts/clear with JSON accept header
	req := httptest.NewRequest("POST", "/admin/prompts/clear", strings.NewReader("all=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", rec.Code)
	}

	// Verify history is now empty in DB
	historyAfter, _ := catalogSvc.ListGeneratedPrompts(ctx, 0, 10)
	if len(historyAfter) != 0 {
		t.Fatalf("expected 0 prompts in history after clear, got %d", len(historyAfter))
	}
}

type studioOllamaMock struct {
	lastCall       string
	lastUserPrompt string
}

func (m *studioOllamaMock) CheckStatus(ctx context.Context, baseURL string) (string, bool) {
	return "1.0", true
}
func (m *studioOllamaMock) ListModels(ctx context.Context, baseURL string) ([]domain.OllamaModelInfo, error) {
	return nil, nil
}
func (m *studioOllamaMock) CheckOMLXStatus(ctx context.Context, baseURL, apiKey string) (bool, int) {
	return false, 0
}
func (m *studioOllamaMock) ListOMLXModels(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error) {
	return nil, nil
}
func (m *studioOllamaMock) ImageToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userHint, thinkLevel string) (string, error) {
	m.lastCall = "ImageToPrompt"
	m.lastUserPrompt = userHint
	return "remixed vision output", nil
}
func (m *studioOllamaMock) ImagesToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userHint, thinkLevel string) (string, error) {
	m.lastCall = "ImagesToPrompt"
	m.lastUserPrompt = userHint
	return "remixed multi-vision output", nil
}
func (m *studioOllamaMock) TextToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, inputConcept, thinkLevel string) (string, error) {
	m.lastCall = "TextToPrompt"
	m.lastUserPrompt = inputConcept
	return "remixed text output", nil
}
func (m *studioOllamaMock) AnalyzeImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userPrompt, thinkLevel string) (string, error) {
	return "", nil
}
func (m *studioOllamaMock) AnalyzeImages(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userPrompt, thinkLevel string) (string, error) {
	return "", nil
}
func (m *studioOllamaMock) EmbedText(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, text string) ([]float32, error) {
	return nil, nil
}
func (m *studioOllamaMock) EmbedImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model string, imageBytes []byte) ([]float32, error) {
	return nil, nil
}

func TestRemixStudioOriginalCaptionAndUserRequest(t *testing.T) {
	ctx := context.Background()
	mediaDir := t.TempDir()
	cacheDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test_studio_remix.db")

	_ = os.WriteFile(filepath.Join(mediaDir, "portrait.png"), []byte("pngdata"), 0644)

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockAI := &studioOllamaMock{}
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, mockAI)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())

	rootID, _ := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{Path: mediaDir, Label: "Root"})
	assetID, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RootID:    rootID,
		RelPath:   "portrait.png",
		FileName:  "portrait.png",
		MediaType: domain.MediaTypeImage,
		Metadata: domain.GenerationParams{
			PositivePrompt: "woman in a classic trench coat, soft film grain",
		},
	})
	if err != nil {
		t.Fatalf("failed to insert asset: %v", err)
	}

	srv, err := NewServer(mediaDir, cacheDir, "NoopVision", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("failed to construct web server: %v", err)
	}
	handler := srv.Handler()

	// 1. GET /?tab=studio&asset_id=<id> preloads prompt into Original Caption and leaves User Request empty
	reqGet := httptest.NewRequest("GET", "/?tab=studio&asset_id="+strconv.FormatInt(assetID, 10), nil)
	recGet := httptest.NewRecorder()
	handler.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", recGet.Code)
	}
	body := recGet.Body.String()
	expectedOrigTextarea := `id="studio-original-caption"`
	if !strings.Contains(body, expectedOrigTextarea) {
		t.Fatalf("expected studio-original-caption textarea in HTML")
	}
	origMarker := `placeholder="(No original caption/prompt found — optionally paste or write one here)">woman in a classic trench coat, soft film grain</textarea>`
	if !strings.Contains(body, origMarker) {
		t.Errorf("expected original prompt preloaded in Original Caption textarea")
	}
	userReqEmptyMarker := `id="studio-prompt-input"`
	if !strings.Contains(body, userReqEmptyMarker) || !strings.Contains(body, `></textarea>`) {
		t.Errorf("expected User Request textarea to be empty by default when remixing an asset")
	}

	// 2. POST /admin/ollama/image2prompt with edited original_caption and separate user_hint
	form := url.Values{
		"asset_id":         {strconv.FormatInt(assetID, 10)},
		"profile_slug":     {"flux"},
		"mode":             {"vision"},
		"original_caption": {"woman in a futuristic silver coat, 35mm film"},
		"user_hint":        {"add heavy neon rain at night"},
	}
	reqPost := httptest.NewRequest("POST", "/admin/ollama/image2prompt", strings.NewReader(form.Encode()))
	reqPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqPost.Header.Set("X-Requested-With", "XMLHttpRequest")
	recPost := httptest.NewRecorder()
	handler.ServeHTTP(recPost, reqPost)

	if recPost.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on POST, got %d: %s", recPost.Code, recPost.Body.String())
	}
	wantPrompt := "woman in a futuristic silver coat, 35mm film\n\nUSER REQUEST: add heavy neon rain at night"
	if mockAI.lastUserPrompt != wantPrompt {
		t.Errorf("expected model prompt %q, got %q", wantPrompt, mockAI.lastUserPrompt)
	}

	var jsonResp map[string]interface{}
	if err := json.Unmarshal(recPost.Body.Bytes(), &jsonResp); err != nil {
		t.Fatalf("failed to parse JSON response: %v", err)
	}
	if jsonResp["original_caption"] != "woman in a futuristic silver coat, 35mm film" {
		t.Errorf("unexpected original_caption in JSON response: %v", jsonResp["original_caption"])
	}
	if jsonResp["input_concept"] != "add heavy neon rain at night" {
		t.Errorf("unexpected input_concept in JSON response: %v", jsonResp["input_concept"])
	}
}

func TestEmbeddedStaticThreeJSAssets(t *testing.T) {
	srv, err := NewServer(t.TempDir(), t.TempDir(), "none", nil, nil, nil)
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	handler := srv.Handler()

	paths := []string{
		"/static/vendor/three/three.module.min.js",
		"/static/vendor/three/addons/controls/OrbitControls.js",
		"/static/vendor/three/addons/controls/TransformControls.js",
		"/static/vendor/three/addons/geometries/RoundedBoxGeometry.js",
		"/static/js/director3d/mannequin.js",
		"/static/js/director3d/poses3d.js",
		"/static/js/director3d/props3d.js",
		"/static/js/director3d/interactions3d.js",
		"/static/js/director3d/engine.js",
		"/static/js/director3d/projection.js",
		"/static/js/director3d/compat.js",
		"/static/js/director3d/presets-ui.js",
		"/static/js/director3d/director3d.js",
	}
	for _, p := range paths {
		req := httptest.NewRequest("GET", p, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s returned %d, want 200", p, rec.Code)
		}
		ct := rec.Header().Get("Content-Type")
		if !strings.Contains(ct, "javascript") {
			t.Errorf("GET %s Content-Type = %q, want javascript", p, ct)
		}
	}
}
