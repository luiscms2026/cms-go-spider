package db

import "testing"

func TestSplitSQLStatementsIgnoresSemicolonsInComments(t *testing.T) {
	input := "CREATE TABLE a (id int) COMMENT='a;b';\nCREATE TABLE b (id int);"

	stmts := SplitSQLStatements(input)

	if len(stmts) != 2 {
		t.Fatalf("expected 2 statements, got %d: %#v", len(stmts), stmts)
	}
	if stmts[0] != "CREATE TABLE a (id int) COMMENT='a;b'" {
		t.Fatalf("unexpected first statement: %q", stmts[0])
	}
}
