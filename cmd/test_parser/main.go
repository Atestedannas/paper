package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/paper-format-checker/backend/pkg/formatchecker"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("用法: go run cmd/test_parser/main.go <模板文件路径>")
		os.Exit(1)
	}

	templatePath := os.Args[1]
	
	fmt.Printf("===解析模板: %s===\n", templatePath)
	
	// 使用TemplateParser解析模板
	parser := formatchecker.NewTemplateParser()
	standard, err := parser.ParseTemplate(templatePath)
	if err != nil {
		log.Fatalf("解析失败: %v", err)
	}

	fmt.Printf("✅ 解析成功\n\n")
	fmt.Printf("标准名称: %s\n", standard.Name)
	fmt.Printf("描述: %s\n\n", standard.Description)

	fmt.Println("===页面设置===")
	fmt.Printf("纸张大小: %s\n", standard.PageSetup.PaperSize)
	fmt.Printf("页边距: 上%.2fcm 下%.2fcm 左%.2fcm 右%.2fcm\n",
		standard.PageSetup.MarginTop,
		standard.PageSetup.MarginBottom,
		standard.PageSetup.MarginLeft,
		standard.PageSetup.MarginRight)
	fmt.Printf("页眉距离: %.2fcm (%.0f twips)\n",
		standard.PageSetup.HeaderDistance,
		standard.PageSetup.HeaderDistance*567)
	fmt.Printf("页脚距离: %.2fcm (%.0f twips)\n\n",
		standard.PageSetup.FooterDistance,
		standard.PageSetup.FooterDistance*567)

	fmt.Println("===标题样式===")
	for _, h := range standard.HeadingStyles {
		fmt.Printf("Level %d: %s, %s, %.1fpt, 加粗=%v, 对齐=%s\n",
			h.Level, h.Name, h.FontName, h.FontSize, h.Bold, h.Alignment)
	}

	fmt.Println("\n===段落样式===")
	for _, p := range standard.ParagraphStyles {
		fmt.Printf("%s: %s, %.1fpt, 对齐=%s, 行距=%.1fpt, 首行缩进=%.1f字符\n",
			p.Name, p.FontName, p.FontSize, p.Alignment, p.LineSpacing, p.FirstLineIndent)
	}

	fmt.Println("\n===表格样式===")
	fmt.Printf("题注前缀: %s, 字体: %s, 字号: %.1fpt, 位置: %s\n",
		standard.TableStyle.CaptionPrefix,
		standard.TableStyle.FontName,
		standard.TableStyle.FontSize,
		standard.TableStyle.CaptionPosition)

	fmt.Println("\n===图表样式===")
	fmt.Printf("题注前缀: %s, 字体: %s, 字号: %.1fpt, 位置: %s\n",
		standard.FigureStyle.CaptionPrefix,
		standard.FigureStyle.FontName,
		standard.FigureStyle.FontSize,
		standard.FigureStyle.CaptionPosition)

	fmt.Println("\n===参考文献样式===")
	fmt.Printf("样式: %s, 字体: %s, 字号: %.1fpt, 行距: %.1fpt\n",
		standard.ReferenceStyle.Style,
		standard.ReferenceStyle.FontName,
		standard.ReferenceStyle.FontSize,
		standard.ReferenceStyle.LineSpacing)

	// 保存为JSON
	outputPath := "output/parsed-standard.json"
	data, _ := json.MarshalIndent(standard, "", "  ")
	os.WriteFile(outputPath, data, 0644)
	fmt.Printf("\n✅ 已保存到: %s\n", outputPath)

	// 测试修复流程
	if len(os.Args) >= 3 {
		studentPath := os.Args[2]
		fmt.Printf("\n===测试修复流程===\n")
		fmt.Printf("学生论文: %s\n", studentPath)

		checker := &formatchecker.DOCXChecker{}
		ctx := context.Background()
		outputPath, err := checker.FixDocumentDirectly(ctx, studentPath, *standard)
		if err != nil {
			log.Fatalf("修复失败: %v", err)
		}

		fmt.Printf("✅ 修复完成: %s\n", outputPath)
		fmt.Println("\n下一步验证:")
		fmt.Printf("go run ./cmd/format_validator --student \"%s\" --template \"%s\" --out \"output/test-validate.json\"\n",
			outputPath, templatePath)
	}
}
