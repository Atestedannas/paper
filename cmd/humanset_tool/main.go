// humanset_tool 提供人工标注集的无 AI 辅助工具：
// 1. skeleton：从脱敏源 DOCX 提取段落 NodeID 生成空白标注骨架与对照表；
// 2. freeze-manifest：重算源/模板与留出集文件 SHA-256；
// 3. validate：校验切分防泄漏、三方独立性、NodeID 对齐与七大类别 kappa；
// 4. template-checklist：对学校模板 DOCX 去重并生成七大类别人工核对工作台。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/paper-format-checker/backend/internal/eval/humanset"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "skeleton":
		err = runSkeleton(args)
	case "freeze-manifest":
		err = runFreezeManifest(args)
	case "validate":
		err = runValidate(args)
	case "template-checklist":
		err = runTemplateChecklist(args)
	case "export-worksheets":
		err = runExportWorksheets(args)
	case "import-csv":
		err = runImportCSV(args)
	case "diff-annotations":
		err = runDiffAnnotations(args)
	case "export-records":
		err = runExportRecords(args)
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		printUsage()
		err = fmt.Errorf("unknown subcommand %q", sub)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `用法: humanset_tool <subcommand> [flags]

子命令:
  skeleton            生成空白三方标注 JSON 骨架与段落 NodeID 对照表
  freeze-manifest     刷新并冻结 manifest.json 中的文件 SHA-256
  validate            校验数据集切分防泄漏、NodeID 对齐与 Cohen's kappa
  template-checklist  盘点学校模板 DOCX（按 SHA-256 去重）并生成核对清单
  export-worksheets   生成七大类别无 AI 空白双盲工作表 CSV 与操作说明
  import-csv          将人工标注 CSV 导入已有标注 JSON（支持 -category 指定类别）
  diff-annotations    比对 annotator-a 与 annotator-b 的全类别分歧并导出裁决表
  export-records      按分集（dev/heldout）导出确定性角色与自动执行对照记录`)
}

func runSkeleton(args []string) error {
	fs := flag.NewFlagSet("skeleton", flag.ContinueOnError)
	dir := fs.String("dir", "", "数据集根目录")
	docID := fs.String("doc-id", "", "文档标识 doc_id")
	source := fs.String("source", "", "源 DOCX 路径（相对 dir；省略时从 manifest.json 读取）")
	annA := fs.String("annotator-a", "AnnotatorA", "标注员 A 姓名/标识")
	annB := fs.String("annotator-b", "AnnotatorB", "标注员 B 姓名/标识")
	adj := fs.String("adjudicator", "Adjudicator", "裁决人姓名/标识")
	date := fs.String("date", time.Now().Format("2006-01-02"), "标注日期 YYYY-MM-DD")
	overwrite := fs.Bool("overwrite", false, "是否允许覆盖已存在的标注 JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*dir) == "" || strings.TrimSpace(*docID) == "" {
		return fmt.Errorf("-dir and -doc-id are required")
	}

	var doc humanset.DocumentEntry
	if strings.TrimSpace(*source) == "" {
		m, err := humanset.LoadManifest(*dir)
		if err != nil {
			return err
		}
		found := false
		for _, entry := range m.Documents {
			if entry.DocID == *docID {
				doc = entry
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("doc_id %q not found in manifest.json", *docID)
		}
	} else {
		srcRel := strings.TrimSpace(*source)
		if filepath.IsAbs(srcRel) {
			rel, err := filepath.Rel(*dir, srcRel)
			if err != nil {
				return err
			}
			srcRel = rel
		}
		srcRel = filepath.ToSlash(srcRel)
		doc = humanset.DocumentEntry{
			DocID:       *docID,
			SourceDOCX:  srcRel,
			AnnotatorA:  *annA,
			AnnotatorB:  *annB,
			Adjudicator: *adj,
			Annotations: humanset.AnnotationPaths{
				AnnotatorA:  fmt.Sprintf("annotations/%s/annotator-a.json", *docID),
				AnnotatorB:  fmt.Sprintf("annotations/%s/annotator-b.json", *docID),
				Adjudicated: fmt.Sprintf("annotations/%s/adjudicated.json", *docID),
			},
		}
	}

	worksheet, err := humanset.WriteDocAnnotationSkeleton(*dir, doc, *date, *overwrite)
	if err != nil {
		return err
	}
	fmt.Printf("generated skeleton for %s; worksheet: %s\n", doc.DocID, worksheet)
	return nil
}

func runFreezeManifest(args []string) error {
	fs := flag.NewFlagSet("freeze-manifest", flag.ContinueOnError)
	dir := fs.String("dir", "", "数据集根目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*dir) == "" {
		return fmt.Errorf("-dir is required")
	}
	m, err := humanset.FreezeManifestHashes(*dir)
	if err != nil {
		return err
	}
	fmt.Printf("manifest hashes frozen: docs=%d heldout_files=%d\n", len(m.Documents), len(m.HeldOutFilesSHA256))
	return nil
}

func runValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	dir := fs.String("dir", "", "数据集根目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*dir) == "" {
		return fmt.Errorf("-dir is required")
	}
	summary, err := humanset.ValidateDataset(*dir)
	if err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(encoded))
	return nil
}

func runTemplateChecklist(args []string) error {
	fs := flag.NewFlagSet("template-checklist", flag.ContinueOnError)
	var specs stringSliceFlag
	fs.Var(&specs, "template", "模板描述 school_id:template_id:path（可重复指定）")
	outPath := fs.String("out", "", "可选输出 Markdown 文件路径（默认输出到 stdout）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(specs) == 0 {
		return fmt.Errorf("at least one -template flag is required")
	}

	seenHashes := make(map[string]bool)
	items := make([]humanset.TemplateInventoryItem, 0, len(specs))
	for _, spec := range specs {
		parts := strings.SplitN(spec, ":", 3)
		if len(parts) != 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
			return fmt.Errorf("invalid -template %q, want school_id:template_id:path", spec)
		}
		item, err := humanset.InspectTemplateDOCX(parts[0], parts[1], parts[2])
		if err != nil {
			return err
		}
		if seenHashes[item.SHA256] {
			continue
		}
		seenHashes[item.SHA256] = true
		items = append(items, item)
	}

	md := humanset.RenderTemplateChecklistMarkdown(items)
	if strings.TrimSpace(*outPath) != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(*outPath, []byte(md), 0o600); err != nil {
			return err
		}
		fmt.Printf("wrote template checklist (%d unique templates) to %s\n", len(items), *outPath)
		return nil
	}
	fmt.Print(md)
	return nil
}

func runExportWorksheets(args []string) error {
	fs := flag.NewFlagSet("export-worksheets", flag.ContinueOnError)
	sourcePath := fs.String("source", "", "源 DOCX 路径")
	docID := fs.String("doc-id", "", "文档标识 doc_id")
	outDir := fs.String("out-dir", "", "输出工作表目录路径")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*sourcePath) == "" || strings.TrimSpace(*docID) == "" || strings.TrimSpace(*outDir) == "" {
		return fmt.Errorf("-source, -doc-id and -out-dir are required")
	}
	files, err := humanset.WriteCategoryWorksheets(*sourcePath, *docID, *outDir)
	if err != nil {
		return err
	}
	fmt.Printf("generated %d blank dual-blind worksheet files in %s\n", len(files), *outDir)
	return nil
}

func runImportCSV(args []string) error {
	fs := flag.NewFlagSet("import-csv", flag.ContinueOnError)
	category := fs.String("category", "role", "导入类别：role, rule, output, protected_output, page, table, header_footer 或 toc")
	csvPath := fs.String("csv", "", "输入的人工标注 CSV 文件路径")
	outPath := fs.String("out", "", "目标标注 JSON 文件路径（须已由 skeleton 初始化）")
	sourcePath := fs.String("source", "", "可选：对应 source.docx 路径，用于校验 NodeID 存在性")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*csvPath) == "" || strings.TrimSpace(*outPath) == "" {
		return fmt.Errorf("-csv and -out are required")
	}
	count, err := humanset.ImportCategoryCSVIntoAnnotation(*category, *outPath, *csvPath, *sourcePath)
	if err != nil {
		return err
	}
	fmt.Printf("imported %d %s annotations into %s\n", count, strings.TrimSpace(*category), *outPath)
	return nil
}

func runDiffAnnotations(args []string) error {
	fs := flag.NewFlagSet("diff-annotations", flag.ContinueOnError)
	annAPath := fs.String("a", "", "annotator_a 标注 JSON 路径")
	annBPath := fs.String("b", "", "annotator_b 标注 JSON 路径")
	outPath := fs.String("out", "", "可选输出分歧对照 CSV 路径（默认输出到 stdout）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*annAPath) == "" || strings.TrimSpace(*annBPath) == "" {
		return fmt.Errorf("-a and -b are required")
	}
	diffs, err := humanset.DiffAnnotationFiles(*annAPath, *annBPath)
	if err != nil {
		return err
	}
	csvBytes, err := humanset.RenderDisagreementsCSV(diffs)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*outPath) != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(*outPath, csvBytes, 0o600); err != nil {
			return err
		}
		fmt.Printf("found %d disagreements; wrote CSV to %s\n", len(diffs), *outPath)
		return nil
	}
	fmt.Print(string(csvBytes))
	return nil
}

func runExportRecords(args []string) error {
	fs := flag.NewFlagSet("export-records", flag.ContinueOnError)
	dir := fs.String("dir", "", "数据集根目录")
	split := fs.String("split", humanset.SplitDev, "导出分集：dev 或 heldout（heldout 仅用于只读泛化评估）")
	outPath := fs.String("out", "", "可选输出 JSON 文件路径（默认输出到 stdout）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*dir) == "" {
		return fmt.Errorf("-dir is required")
	}

	var (
		records []humanset.CalibrationRecord
		err     error
	)
	switch strings.TrimSpace(*split) {
	case humanset.SplitDev:
		records, err = humanset.ExportDevCalibrationRecords(*dir)
	case humanset.SplitHeldOut:
		records, err = humanset.ExportHeldOutEvaluationRecords(*dir)
	default:
		return fmt.Errorf("invalid -split %q: want %q or %q", *split, humanset.SplitDev, humanset.SplitHeldOut)
	}
	if err != nil {
		return err
	}

	encoded, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if strings.TrimSpace(*outPath) != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(*outPath, encoded, 0o600); err != nil {
			return err
		}
		fmt.Printf("exported %d %s records to %s\n", len(records), *split, *outPath)
		return nil
	}
	fmt.Print(string(encoded))
	return nil
}
