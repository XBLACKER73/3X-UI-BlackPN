package database

import (
	"os"
	"path/filepath"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/testpg"
)

func TestShopInterruptedDeliveryRecoversOnInitialization(t *testing.T) {
	t.Setenv("XUI_DB_TYPE", "sqlite")
	path := filepath.Join(t.TempDir(), "x-ui.db")
	if err := InitDB(path); err != nil {
		t.Fatalf("initialize database: %v", err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	order := &model.ShopOrder{TgUserID: 1, Status: model.ShopOrderProcessing, DeliveryEmail: "reserved", DeliverySubID: "secret", DeliveryExpiry: 123456}
	if err := GetDB().Create(order).Error; err != nil {
		t.Fatalf("create processing order: %v", err)
	}
	if err := CloseDB(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	if err := OpenInitializedDB(path); err != nil {
		t.Fatalf("open for CLI: %v", err)
	}
	var before model.ShopOrder
	if err := GetDB().First(&before, order.Id).Error; err != nil || before.Status != model.ShopOrderProcessing {
		t.Fatalf("CLI open changed processing order: %#v, %v", before, err)
	}
	if err := CloseDB(); err != nil {
		t.Fatalf("close CLI database: %v", err)
	}
	if err := InitDB(path); err != nil {
		t.Fatalf("reinitialize database: %v", err)
	}
	var after model.ShopOrder
	if err := GetDB().First(&after, order.Id).Error; err != nil {
		t.Fatalf("read recovered order: %v", err)
	}
	if after.Status != model.ShopOrderPending || after.Email != "" || after.DeliveryEmail != "reserved" || after.DeliverySubID != "secret" || after.DeliveryExpiry != 123456 {
		t.Fatalf("interrupted order did not retain its reservation and return to pending: %#v", after)
	}
}

func TestShopDeliveryMigrationAndRecoveryPostgres(t *testing.T) {
	if os.Getenv("XUI_DB_TYPE") != DialectPostgres || os.Getenv("XUI_DB_DSN") == "" {
		t.Skip("requires a disposable PostgreSQL database")
	}
	cleanup, err := testpg.IsolatePackage("shop_recovery")
	if err != nil {
		t.Fatalf("isolate PostgreSQL schema: %v", err)
	}
	t.Cleanup(cleanup)
	legacy, err := gorm.Open(postgres.Open(os.Getenv("XUI_DB_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open legacy PostgreSQL database: %v", err)
	}
	ddl := `CREATE TABLE shop_orders (id BIGSERIAL PRIMARY KEY, tg_user_id BIGINT, plan_id TEXT, plan_title TEXT, traffic_gb BIGINT, days BIGINT, price BIGINT, inbound_id BIGINT, inbound_ids TEXT, status TEXT, email TEXT, created_at BIGINT, updated_at BIGINT)`
	if err := legacy.Exec(ddl).Error; err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	if err := legacy.Exec(`INSERT INTO shop_orders (id, tg_user_id, plan_id, price, status, email) VALUES (7, 42, 'old', 120000, 'approved', 'buyer')`).Error; err != nil {
		t.Fatalf("seed legacy order: %v", err)
	}
	handle, err := legacy.DB()
	if err != nil {
		t.Fatalf("legacy connection: %v", err)
	}
	if err := handle.Close(); err != nil {
		t.Fatalf("close legacy connection: %v", err)
	}
	if err := InitDB(""); err != nil {
		t.Fatalf("migrate legacy database: %v", err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	var old model.ShopOrder
	if err := GetDB().First(&old, 7).Error; err != nil || old.Status != model.ShopOrderApproved || old.Email != "buyer" || old.Price != 120000 || old.DeliveryEmail != "" {
		t.Fatalf("legacy order after migration = %#v, %v", old, err)
	}
	processing := &model.ShopOrder{TgUserID: 43, Status: model.ShopOrderProcessing, DeliveryEmail: "reserved", DeliverySubID: "secret", DeliveryExpiry: 123456}
	if err := GetDB().Create(processing).Error; err != nil {
		t.Fatalf("create processing order: %v", err)
	}
	if err := CloseDB(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	if err := InitDB(""); err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	var recovered model.ShopOrder
	if err := GetDB().First(&recovered, processing.Id).Error; err != nil || recovered.Status != model.ShopOrderPending || recovered.DeliveryEmail != "reserved" || recovered.DeliverySubID != "secret" || recovered.DeliveryExpiry != 123456 {
		t.Fatalf("recovered order = %#v, %v", recovered, err)
	}
}

func TestShopDeliveryMigrationPreservesLegacyOrders(t *testing.T) {
	t.Setenv("XUI_DB_TYPE", "sqlite")
	path := filepath.Join(t.TempDir(), "x-ui.db")
	legacy, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	ddl := `CREATE TABLE shop_orders (id integer PRIMARY KEY AUTOINCREMENT, tg_user_id integer, plan_id text, plan_title text, traffic_gb integer, days integer, price integer, inbound_id integer, inbound_ids text, status text, email text, created_at integer, updated_at integer)`
	if err := legacy.Exec(ddl).Error; err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	if err := legacy.Exec(`INSERT INTO shop_orders (id, tg_user_id, plan_id, price, status, email) VALUES (7, 42, 'old', 120000, 'approved', 'buyer')`).Error; err != nil {
		t.Fatalf("seed legacy order: %v", err)
	}
	sqlDB, err := legacy.DB()
	if err != nil {
		t.Fatalf("legacy connection: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close legacy database: %v", err)
	}
	if err := InitDB(path); err != nil {
		t.Fatalf("migrate legacy database: %v", err)
	}
	t.Cleanup(func() { _ = CloseDB() })
	var order model.ShopOrder
	if err := GetDB().First(&order, 7).Error; err != nil {
		t.Fatalf("read migrated order: %v", err)
	}
	if order.TgUserID != 42 || order.Price != 120000 || order.Status != model.ShopOrderApproved || order.Email != "buyer" || order.DeliveryEmail != "" || order.DeliverySubID != "" || order.DeliveryExpiry != 0 {
		t.Fatalf("legacy order changed during migration: %#v", order)
	}
}
