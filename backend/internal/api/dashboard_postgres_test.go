package api

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"sni-gateway/internal/db"
	"sni-gateway/internal/gateway"
	"sni-gateway/internal/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Use a single connection with a temporary schema. Never migrate real tables.
func TestDashboardAndRuleSearchPostgres(t *testing.T) {
	dsn := os.Getenv("SNI_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SNI_TEST_DATABASE_URL to use a disposable PostgreSQL database")
	}
	database, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous })
	exec := func(sql string) {
		t.Helper()
		if err := database.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TEMP TABLE exits(
		id bigint PRIMARY KEY, name text, enabled boolean, status text, config_json jsonb,
		runtime text, protocol text, provider text, country text, city text, public_ip text,
		endpoint_ip text, created_at timestamptz, updated_at timestamptz)`)
	exec("CREATE TEMP TABLE subscriptions(enabled boolean)")
	exec("CREATE TEMP TABLE rules(id bigint PRIMARY KEY, pattern text, exit_id bigint, priority int, source text, enabled boolean, folder_id bigint)")
	exec("CREATE TEMP TABLE publish_histories(id bigint PRIMARY KEY, created_at timestamptz, version text, status text, message text, config text)")
	exec("ALTER TABLE rules ADD COLUMN sub_id bigint")
	for i := 0; i < 2; i++ {
		if err := db.EnsureRuleIndexes(t.Context(), database); err != nil {
			t.Fatal(err)
		}
	}
	app := fiber.New()
	server := &Server{ingress: &gateway.Server{MaxConnections: 123}}
	app.Get("/stats", server.dashboardStats)
	app.Get("/rules", NewRuleHandler(nil).List)
	get := func(path string, want int, target any) {
		t.Helper()
		resp, err := app.Test(httptest.NewRequest("GET", path, nil), 5000)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want || strings.Contains(string(body), "private-fixture") {
			t.Fatalf("%s returned %d: %s (%v)", path, resp.StatusCode, body, err)
		}
		if err := json.Unmarshal(body, target); err != nil {
			t.Fatal(err)
		}
	}

	var snapshot dashboardSnapshot
	get("/stats", 200, &snapshot)
	if snapshot.LastPublish.ID != 0 || snapshot.ExitCount != 0 {
		t.Fatalf("unexpected empty state: %+v", snapshot)
	}
	exec(`INSERT INTO exits(id,name,enabled,status,config_json) VALUES (1,'Tokyo',true,'running','{"key":"private-fixture"}'),(2,'Osaka',false,'running',NULL)`)
	exec("INSERT INTO subscriptions VALUES (true),(true),(false)")
	exec(`INSERT INTO rules VALUES (1,'alpha.test',1,10,'manual',true,1),(2,'beta.test',2,10,'manual',false,NULL),
		(3,'alpha.test',1,10,'subscription',true,NULL),(4,'tokyo.test',NULL,20,'manual',false,NULL)`)
	exec(`INSERT INTO publish_histories VALUES (1,now(),'old','success','',''),(2,now(),'new','rollback','done','private-fixture')`)
	get("/stats", 200, &snapshot)
	if snapshot.ExitCount != 1 || snapshot.RunningExitCount != 2 || snapshot.RuleCount != 1 ||
		snapshot.SubCount != 2 || snapshot.LastPublish.ID != 2 || snapshot.LastPublish.Version != "new" {
		t.Fatalf("incorrect counts or latest publish: %+v", snapshot)
	}
	var chunk struct {
		Rules []models.Rule
		Next  string `json:"next_cursor"`
	}
	get("/rules?cursor=start&limit=2", 200, &chunk)
	if len(chunk.Rules) != 2 || chunk.Rules[0].ID != 4 || chunk.Next != "10:1" {
		t.Fatalf("first cursor page %+v", chunk)
	}
	get("/rules?cursor="+chunk.Next+"&limit=2", 200, &chunk)
	if len(chunk.Rules) != 1 || chunk.Rules[0].ID != 2 || chunk.Next != "" {
		t.Fatalf("last cursor page %+v", chunk)
	}
	get("/rules?cursor=bad", 400, &map[string]any{})
	for query, want := range map[string]int{"TOKYO": 2, "tokyo&folder_id=1": 1, "beta": 1, "%25": 0, "_": 0, "absent": 0} {
		var page struct {
			Total int
			Rules []models.Rule
		}
		get("/rules?page=1&q="+query, 200, &page)
		if page.Total != want || len(page.Rules) != want {
			t.Errorf("search %s returned %+v", query, page)
		}
	}
	exec("ALTER TABLE pg_temp.subscriptions RENAME COLUMN enabled TO unavailable")
	var failure map[string]any
	get("/stats", 503, &failure)
	if len(failure) != 1 || failure["error"] != "Gateway statistics are temporarily unavailable" {
		t.Fatalf("unexpected response on database failure: %+v", failure)
	}
}
