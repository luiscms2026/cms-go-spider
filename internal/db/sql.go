package db

import (
	"context"
	"database/sql"
	"strings"

	_ "github.com/go-sql-driver/mysql"
)

// Open 创建 MySQL 连接并立即 Ping，确保配置可用。
func Open(dsn string) (*sql.DB, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// ExecuteSQL 按语句执行初始化脚本。
func ExecuteSQL(ctx context.Context, db *sql.DB, script string) error {
	for _, stmt := range SplitSQLStatements(script) {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// SplitSQLStatements 按分号拆分 SQL，同时保留引号内的分号。
func SplitSQLStatements(script string) []string {
	var stmts []string
	var b strings.Builder
	var quote rune
	escaped := false

	for _, r := range script {
		if quote != 0 {
			// 已进入字符串或反引号标识符时，分号不能作为语句边界。
			b.WriteRune(r)
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				continue
			}
			if r == quote {
				quote = 0
			}
			continue
		}

		if r == '\'' || r == '"' || r == '`' {
			quote = r
			b.WriteRune(r)
			continue
		}
		if r == ';' {
			stmt := strings.TrimSpace(b.String())
			if stmt != "" {
				stmts = append(stmts, stmt)
			}
			b.Reset()
			continue
		}
		b.WriteRune(r)
	}

	stmt := strings.TrimSpace(b.String())
	if stmt != "" {
		stmts = append(stmts, stmt)
	}
	return stmts
}
