package main

import (
	"context"
	"fmt"
	"os"

	"maccms_spider/internal/cmd"
)

func main() {
	// 将命令行入口委托给 cmd 包，便于在测试中复用 Run。
	if err := cmd.Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
