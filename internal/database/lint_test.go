package database

import (
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/afluem/afluem/db"
)

// lintFrom is the first migration the lint checks; the ones before it ran
// on databases without users.
const lintFrom = 68

// lintExceptions are migrations the lint lets through, each with why its
// lock is short on every database it runs on.
var lintExceptions = map[string]string{}

var (
	lineComment  = regexp.MustCompile(`--[^\n]*`)
	blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	spaces       = regexp.MustCompile(`\s+`)
	createTable  = regexp.MustCompile(`^create (?:unlogged )?table (?:if not exists )?([a-z0-9_."]+)`)
	createIndex  = regexp.MustCompile(`^create (?:unique )?index (concurrently )?(?:if not exists )?([a-z0-9_"]+)? ?on (?:only )?([a-z0-9_."]+)`)
	dropIndex    = regexp.MustCompile(`^drop index (concurrently )?(?:if exists )?([a-z0-9_."]+)`)
	alterTable   = regexp.MustCompile(`^alter table (?:if exists )?(?:only )?([a-z0-9_."]+) (.*)$`)
	volatile     = regexp.MustCompile(`\bdefault [^,]*\b(now|clock_timestamp|statement_timestamp|random|gen_random_uuid|uuidv4|uuidv7|nextval)\(`)
	noTimeout    = regexp.MustCompile(`^(reset (lock_timeout|statement_timeout)|set (local )?(lock_timeout|statement_timeout) (=|to) ('0[a-z]*'|0|default))$`)
)

// lintMigration returns why the statements of a migration could hold a
// long ACCESS EXCLUSIVE lock, or a SHARE lock that blocks writes, on a
// table that already has rows; empty means it is safe on a live database.
func lintMigration(text string) []string {
	text = blockComment.ReplaceAllString(text, " ")
	noTx := regexp.MustCompile(`(?m)^--\s*\+goose NO TRANSACTION\s*$`).MatchString(text)
	text = lineComment.ReplaceAllString(text, " ")
	created := map[string]bool{}
	dropped := map[string]bool{}
	var problems []string
	bad := func(stmt, why string) {
		if len(stmt) > 80 {
			stmt = stmt[:80] + "..."
		}
		problems = append(problems, fmt.Sprintf("%q: %s", stmt, why))
	}
	for raw := range strings.SplitSeq(text, ";") {
		stmt := strings.TrimSpace(spaces.ReplaceAllString(strings.ToLower(raw), " "))
		if stmt == "" {
			continue
		}
		if m := createTable.FindStringSubmatch(stmt); m != nil {
			created[m[1]] = true
			continue
		}
		if strings.Contains(stmt, " concurrently") && !noTx {
			bad(stmt, "CONCURRENTLY cannot run in a transaction: mark the file -- +goose NO TRANSACTION")
		}
		if m := dropIndex.FindStringSubmatch(stmt); m != nil {
			dropped[m[2]] = true
			if m[1] == "" {
				bad(stmt, "DROP INDEX locks its table against reads and writes: use DROP INDEX CONCURRENTLY IF EXISTS in a NO TRANSACTION file")
			}
			continue
		}
		if m := createIndex.FindStringSubmatch(stmt); m != nil {
			switch {
			case m[1] == "" && !created[m[3]]:
				bad(stmt, "CREATE INDEX blocks writes to "+m[3]+" while it builds: use CREATE INDEX CONCURRENTLY in a NO TRANSACTION file")
			case m[1] != "" && (m[2] == "" || !dropped[m[2]]):
				bad(stmt, "a failed CONCURRENTLY build leaves an invalid index that IF NOT EXISTS keeps: name the index and drop it first with DROP INDEX CONCURRENTLY IF EXISTS, so a retry rebuilds it")
			}
			continue
		}
		if m := alterTable.FindStringSubmatch(stmt); m != nil && !created[m[1]] {
			for _, why := range alterProblems(m[2]) {
				bad(stmt, why)
			}
			continue
		}
		if noTimeout.MatchString(stmt) {
			bad(stmt, "migrations run with lock_timeout and statement_timeout set (MigrationLockTimeout, MigrationStatementTimeout); a file may raise them but not turn them off")
		}
		for _, verb := range []string{"vacuum full", "cluster", "lock table", "refresh materialized view "} {
			if strings.HasPrefix(stmt, verb) && !strings.Contains(stmt, "concurrently") {
				bad(stmt, strings.ToUpper(strings.TrimSpace(verb))+" holds an ACCESS EXCLUSIVE lock for its whole run")
			}
		}
	}
	return problems
}

func alterProblems(actions string) []string {
	var out []string
	switch {
	case strings.Contains(actions, " type ") || strings.HasPrefix(actions, "alter column") && strings.Contains(actions, " set data type"):
		out = append(out, "changing a column type rewrites the table under an ACCESS EXCLUSIVE lock: add a new column, backfill it in batches, then switch")
	}
	if strings.Contains(actions, "set not null") {
		out = append(out, "SET NOT NULL scans the table under an ACCESS EXCLUSIVE lock: add CHECK (col IS NOT NULL) NOT VALID, VALIDATE CONSTRAINT it in a later migration, then SET NOT NULL")
	}
	constraint := strings.Contains(actions, "add constraint") || strings.Contains(actions, " references ") ||
		strings.Contains(actions, "foreign key") || strings.Contains(actions, " check (") || strings.Contains(actions, " check(")
	if constraint && !strings.Contains(actions, "not valid") && !strings.Contains(actions, "using index") {
		out = append(out, "a new constraint checks every row under its lock: add it NOT VALID, then VALIDATE CONSTRAINT it in a later migration")
	}
	if (strings.Contains(actions, "primary key") || strings.Contains(actions, " unique")) && !strings.Contains(actions, "using index") {
		out = append(out, "a new primary key or unique constraint builds its index under the lock: build a unique index CONCURRENTLY, then ADD CONSTRAINT ... USING INDEX")
	}
	if volatile.MatchString(actions) {
		out = append(out, "a volatile default rewrites every row under an ACCESS EXCLUSIVE lock: add the column without a default, set the default, then backfill in batches")
	}
	return out
}

func TestMigrationsAreSafeOnALiveDatabase(t *testing.T) {
	files, err := fs.Glob(db.Migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		version, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			t.Fatalf("%s: no version prefix", name)
		}
		if version < lintFrom || lintExceptions[name] != "" {
			continue
		}
		text, err := fs.ReadFile(db.Migrations, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range lintMigration(string(text)) {
			t.Errorf("%s: %s", name, p)
		}
	}
}

func TestLintCatchesLongLocks(t *testing.T) {
	for _, c := range []struct {
		sql  string
		want string
	}{
		{"CREATE INDEX messages_x ON messages (recipient);", "use CREATE INDEX CONCURRENTLY"},
		{"-- +goose NO TRANSACTION\nCREATE INDEX CONCURRENTLY messages_x ON messages (recipient);", "drop it first with DROP INDEX CONCURRENTLY IF EXISTS"},
		{"CREATE INDEX CONCURRENTLY messages_x ON messages (recipient);", "mark the file -- +goose NO TRANSACTION"},
		{"DROP INDEX messages_x;", "use DROP INDEX CONCURRENTLY"},
		{"ALTER TABLE messages ALTER COLUMN recipient TYPE varchar(10);", "rewrites the table"},
		{"ALTER TABLE messages ALTER COLUMN mailbox SET NOT NULL;", "SET NOT NULL scans the table"},
		{"ALTER TABLE messages ADD CONSTRAINT x CHECK (state <> '');", "add it NOT VALID"},
		{"ALTER TABLE messages ADD COLUMN pool uuid REFERENCES ip_pools (id);", "add it NOT VALID"},
		{"ALTER TABLE messages ADD COLUMN token uuid DEFAULT gen_random_uuid();", "a volatile default rewrites"},
		{"ALTER TABLE messages ADD UNIQUE (recipient);", "build a unique index CONCURRENTLY"},
		{"SET lock_timeout = 0;", "not turn them off"},
		{"SET LOCAL statement_timeout TO '0s';", "not turn them off"},
		{"RESET lock_timeout;", "not turn them off"},
		{"VACUUM FULL messages;", "VACUUM FULL holds an ACCESS EXCLUSIVE lock"},
	} {
		problems := strings.Join(lintMigration("-- +goose Up\n"+c.sql), "\n")
		if !strings.Contains(problems, c.want) {
			t.Errorf("%s: want %q, got %q", c.sql, c.want, problems)
		}
	}
	for _, ok := range []string{
		"CREATE TABLE t (id uuid PRIMARY KEY, n int);\nCREATE INDEX t_n ON t (n);\nALTER TABLE t ADD CONSTRAINT n_pos CHECK (n > 0);",
		"-- +goose NO TRANSACTION\nDROP INDEX CONCURRENTLY IF EXISTS messages_x;\nCREATE INDEX CONCURRENTLY messages_x ON messages (recipient);",
		"ALTER TABLE messages ADD COLUMN note text;\nALTER TABLE messages ADD COLUMN tries int NOT NULL DEFAULT 0;",
		"ALTER TABLE messages ALTER COLUMN mailbox DROP NOT NULL;",
		"ALTER TABLE messages ADD CONSTRAINT x CHECK (state <> '') NOT VALID;",
		"SET statement_timeout = '1h';",
	} {
		if problems := lintMigration("-- +goose Up\n" + ok); len(problems) > 0 {
			t.Errorf("%s: %v", ok, problems)
		}
	}
}
