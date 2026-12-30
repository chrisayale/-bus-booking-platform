package database

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

// EnsurePgBouncerParams adds PgBouncer/Neon compatible parameters to the database URL
// These parameters are required to avoid "prepared statement" errors (08P01) with connection poolers
// - prefer_simple_protocol=true: forces simple protocol (no prepared statements)
// - statement_cache_mode=disable: disables statement caching to prevent 08P01 errors
// - binary_parameters=yes: uses binary parameter encoding to prevent parameter count mismatches
//
// NOTE: These parameters should only be added when connecting THROUGH PgBouncer or Neon.
// When connecting directly to PostgreSQL, they will cause "unrecognized configuration parameter" errors.
func EnsurePgBouncerParams(dbURL string) string {
	if dbURL == "" {
		return dbURL
	}
	// Only add PgBouncer params if explicitly requested via environment variable
	// or if the URL already contains a PgBouncer/Neon host pattern
	usePgBouncer := os.Getenv("USE_PGBOUNCER") == "true" ||
		strings.Contains(dbURL, "pgbouncer") ||
		strings.Contains(dbURL, "neon.tech")

	if !usePgBouncer {
		return dbURL
	}

	if !strings.Contains(dbURL, "prefer_simple_protocol=") {
		if strings.Contains(dbURL, "?") {
			dbURL += "&prefer_simple_protocol=true"
		} else {
			dbURL += "?prefer_simple_protocol=true"
		}
	}
	if !strings.Contains(dbURL, "statement_cache_mode=") {
		dbURL += "&statement_cache_mode=disable"
	}
	if !strings.Contains(dbURL, "binary_parameters=") {
		dbURL += "&binary_parameters=yes"
	}
	return dbURL
}

//go:embed migrations/*.sql
var migrationsFS embed.FS

//go:embed seed/init.sql
var seedSQL string

func Connect(databaseURL string) (*sqlx.DB, error) {
	// Ensure PgBouncer/Neon compatible parameters are added
	databaseURL = EnsurePgBouncerParams(databaseURL)
	db, err := sqlx.Connect("postgres", databaseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)

	return db, nil
}

// migrationLockID identifies the advisory lock that serializes migrations when
// several API instances start at the same time.
const migrationLockID = 7203190426

const initialMigration = "001_initial_schema.sql"

// RunMigrations applies each embedded migration exactly once, in file name order.
// Applied files are recorded in schema_migrations. Each migration and its record
// are committed together, so a failure leaves no partial change behind.
func RunMigrations(db *sqlx.DB) error {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("failed to read migrations directory: %w", err)
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	for _, file := range files {
		if err := applyMigration(db, file); err != nil {
			return fmt.Errorf("migration %s failed: %w", file, err)
		}
	}

	return nil
}

func applyMigration(db *sqlx.DB, file string) error {
	content, err := migrationsFS.ReadFile("migrations/" + file)
	if err != nil {
		return fmt.Errorf("failed to read file: %w", err)
	}

	tx, err := db.Beginx()
	if err != nil {
		return fmt.Errorf("failed to start transaction: %w", err)
	}
	defer tx.Rollback()

	// Released automatically at the end of the transaction
	if _, err := tx.Exec(fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d)`, migrationLockID)); err != nil {
		return fmt.Errorf("failed to acquire migration lock: %w", err)
	}
	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			filename VARCHAR(255) PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		return fmt.Errorf("failed to create schema_migrations: %w", err)
	}

	var applied bool
	if err := tx.Get(&applied, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE filename = $1)`, file); err != nil {
		return fmt.Errorf("failed to read schema_migrations: %w", err)
	}
	if applied {
		return nil
	}

	// Databases created before schema_migrations existed already have the initial
	// schema, which cannot be replayed. All later migrations are safe to replay.
	alreadyInPlace := false
	if file == initialMigration {
		if err := tx.Get(&alreadyInPlace, `SELECT to_regclass('organizations') IS NOT NULL`); err != nil {
			return fmt.Errorf("failed to check existing schema: %w", err)
		}
	}

	if alreadyInPlace {
		log.Printf("Recording migration %s (schema already in place)", file)
	} else {
		log.Printf("Running migration: %s", file)
		if _, err := tx.Exec(string(content)); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`INSERT INTO schema_migrations (filename) VALUES ($1)`, file); err != nil {
		return fmt.Errorf("failed to record migration: %w", err)
	}
	return tx.Commit()
}

func RunSeed(db *sqlx.DB) error {
	// Check if seed data already exists
	var orgCount int
	if err := db.Get(&orgCount, `SELECT COUNT(*) FROM organizations`); err != nil {
		// Tables might not exist yet — skip seed
		log.Printf("Seed: skipping (tables not ready): %v", err)
		return nil
	}
	if orgCount > 0 {
		log.Println("Seed: data already exists, skipping")
		return nil
	}

	log.Println("Seed: populating database with demo data...")
	if _, err := db.Exec(seedSQL); err != nil {
		return fmt.Errorf("seed failed: %w", err)
	}
	log.Println("Seed: done")
	return nil
}

const superAdminEmail = "superadmin@ayaletrans.com"

// EnsureSuperAdmin creates the super admin account, or resets its password, from
// SUPER_ADMIN_PASSWORD. Without a password it changes nothing: an existing account keeps
// the password stored in the database.
func EnsureSuperAdmin(db *sqlx.DB, password string) error {
	var currentHash string
	err := db.Get(&currentHash, `SELECT password_hash FROM users WHERE email = $1`, superAdminEmail)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to read super admin: %w", err)
	}

	if password == "" {
		if currentHash == "" {
			log.Println("No super admin account: set SUPER_ADMIN_PASSWORD to create it")
		}
		return nil
	}
	if len(password) < 12 {
		return errors.New("SUPER_ADMIN_PASSWORD must have at least 12 characters")
	}

	hash := currentHash
	if bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(password)) != nil {
		newHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash super admin password: %w", err)
		}
		hash = string(newHash)
	}

	if _, err := db.Exec(`
		INSERT INTO users (email, password_hash, full_name, role, is_verified, is_active)
		VALUES ($1, $2, 'Super Admin', 'super_admin', true, true)
		ON CONFLICT (email) DO UPDATE SET
			password_hash = EXCLUDED.password_hash,
			role = EXCLUDED.role,
			is_verified = true,
			is_active = true,
			updated_at = NOW()`, superAdminEmail, hash); err != nil {
		return fmt.Errorf("failed to ensure super admin: %w", err)
	}
	log.Println("Super admin account ensured")
	return nil
}
