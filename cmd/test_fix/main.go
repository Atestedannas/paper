package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/paper-format-checker/backend/pkg/formatchecker"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("用法: go run cmd/test_fix/main.go <输入文件路径>")
		os.Exit(1)
	}

	inputPath := os.Args[1]
	
	// 创建CQ标准
	standard := formatchecker.FormatStandard{
		Name:        "重庆工程学院标准",
		Description: "重庆工程学院本科毕业论文格式标准",
		PageSetup: formatchecker.PageSetup{
			PaperSize:      "A4",
			MarginTop:      2.5,
			MarginBottom:   2.5,
			MarginLeft:     2.5,
			MarginRight:    2.5,
			HeaderDistance: 1.6,
			FooterDistance: 2.1,
			Gutter:         0,
		},
	}

	// 创建DOCX checker
	checker := &formatchecker.DOCXChecker{}

	// 执行修复
	ctx := context.Background()
	outputPath, err := checker.FixDocumentDirectly(ctx, inputPath, standard)
	if err != nil {
		log.Fatalf("修复失败: %v", err)
	}

	fmt.Printf("✅ 修复成功\n")
	fmt.Printf("输入文件: %s\n", inputPath)
	fmt.Printf("输出文件: %s\n", outputPath)
	fmt.Println("\n下一步：用 format_validator 验证输出")
	fmt.Printf("go run ./cmd/format_validator --student \"%s\" --template \"uploads/cq/template.docx\" --out \"output/test-fix-validate.json\"\n", outputPath)
}
