# 多大学模板支持扩展方案

## 📊 当前状态

**已支持大学**：CQ (重庆工程学院)  
**待扩展大学**：hebtu (河北师大)、ustc (中科大)

## 🎯 格式差异分析

### 页面设置对比

| 大学 | 页边距 (上/下/左/右) | 页眉距离 | 页脚距离 |
|------|---------------------|----------|----------|
| CQ | 2.5 / 2.5 / 2.5 / 2.5 cm | 1.6 cm | 2.1 cm |
| hebtu | 2.5 / 2.5 / 2.5 / 2.5 cm | 1.5 cm | 1.75 cm |
| ustc | 2.54 / 2.54 / 3.17 / 3.17 cm | 1.5 cm | 1.75 cm |

### 关键发现

1. **页眉页脚距离**：hebtu和ustc使用相同值(851/992 twips)，与CQ不同
2. **页边距**：ustc使用非对称页边距（左右更宽），符合装订线需求
3. **hebtu和ustc共享**：相同的页眉页脚距离设置

## 🔧 实现策略

### 方案1：多标准配置文件（推荐）

在 `pkg/formatchecker/` 下为每所大学创建独立标准：

```
pkg/formatchecker/
├── cqcec_standard.go      # 重庆工程学院（已存在）
├── hebtu_standard.go      # 河北师范大学（新增）
├── ustc_standard.go       # 中国科学技术大学（新增）
└── common_standard.go     # 通用标准（已存在）
```

### 方案2：配置文件驱动

创建JSON/YAML配置文件，运行时加载：

```
configs/
├── cq.json
├── hebtu.json
└── ustc.json
```

**采用方案1**：更符合当前代码结构，编译时类型安全，易于维护。

## 📋 实现步骤

### 步骤1：创建hebtu标准配置

```go
// pkg/formatchecker/hebtu_standard.go
package formatchecker

func HebtuFormatStandard() FormatStandard {
	return FormatStandard{
		Name:        "河北师范大学标准",
		Description: "河北师范大学本科毕业论文格式标准",
		PageSetup: PageSetup{
			PaperSize:      "A4",
			MarginTop:      2.5,
			MarginBottom:   2.5,
			MarginLeft:     2.5,
			MarginRight:    2.5,
			HeaderDistance: 1.5,  // 851 twips
			FooterDistance: 1.75, // 992 twips
			Gutter:         0,
		},
		// HeadingStyles, ParagraphStyles等与CQ相同或类似
		// 可以复用CQCECFormatStandard()的大部分配置
	}
}

func HebtuHeaderFooterConfig() HeaderFooterConfig {
	return HeaderFooterConfig{
		HeaderDistance:    1.5,
		FooterDistance:    1.75,
		FontName:          "宋体",
		FontSize:          "五号",
		Underline:         true,
		StartFromAbstract: true,
		PrintMode:         PrintModeSingleSided,
		MainBodyHeader: MainBodyHeader{
			Enable:    true,
			LeftPage:  "河北师范大学本科毕业论文",
			RightPage: "",
		},
		PageNumberConfig: PageNumberConfig{
			FrontMatterFormat:   PageNumberRoman,
			MainBodyFormat:      PageNumberArabic,
			FrontMatterStartNum: 1,
			MainBodyStartNum:    1,
			Position:            "center",
		},
	}
}
```

### 步骤2：创建ustc标准配置

```go
// pkg/formatchecker/ustc_standard.go
package formatchecker

func UstcFormatStandard() FormatStandard {
	return FormatStandard{
		Name:        "中国科学技术大学标准",
		Description: "中国科学技术大学本科毕业论文格式标准",
		PageSetup: PageSetup{
			PaperSize:      "A4",
			MarginTop:      2.54,  // 1440 twips
			MarginBottom:   2.54,
			MarginLeft:     3.17,  // 1797 twips - 装订线需求
			MarginRight:    3.17,
			HeaderDistance: 1.5,   // 851 twips
			FooterDistance: 1.75,  // 992 twips
			Gutter:         0,
		},
		// 其他配置...
	}
}

func UstcHeaderFooterConfig() HeaderFooterConfig {
	config := HebtuHeaderFooterConfig() // 复用hebtu的页眉页脚距离
	config.MainBodyHeader.LeftPage = "中国科学技术大学本科毕业论文"
	return config
}
```

### 步骤3：修改format_validator支持多大学

在 `cmd/format_validator/format_validator.go` 中：

```go
// 添加命令行参数
var school = flag.String("school", "cq", "学校代码: cq/hebtu/ustc")

// 根据学校代码选择验证标准
func getValidationStandard(schoolCode string) validationStandard {
	switch schoolCode {
	case "cq":
		return cqValidationStandard()
	case "hebtu":
		return hebtuValidationStandard()
	case "ustc":
		return ustcValidationStandard()
	default:
		log.Fatalf("不支持的学校代码: %s", schoolCode)
		return validationStandard{}
	}
}

func hebtuValidationStandard() validationStandard {
	return validationStandard{
		headerDistance: 851,  // 1.5cm
		footerDistance: 992,  // 1.75cm
		margins:        [4]int{1418, 1418, 1418, 1418},
		schoolName:     "河北师范大学",
		// ...
	}
}

func ustcValidationStandard() validationStandard {
	return validationStandard{
		headerDistance: 851,  // 1.5cm
		footerDistance: 992,  // 1.75cm
		margins:        [4]int{1440, 1440, 1797, 1797}, // 上/下/左/右
		schoolName:     "中国科学技术大学",
		// ...
	}
}
```

### 步骤4：修改DOCXChecker支持学校选择

在 `pkg/formatchecker/docx_checker.go` 中：

```go
// 添加学校标识字段
type DOCXChecker struct {
	School string // "cq", "hebtu", "ustc"
}

// FixDocumentDirectly中根据学校选择配置
func (c *DOCXChecker) FixDocumentDirectly(ctx context.Context, docPath string, standard FormatStandard) (string, error) {
	// ... 现有代码 ...
	
	// 根据学校选择页眉页脚配置
	var headerConfig HeaderFooterConfig
	switch c.School {
	case "hebtu":
		headerConfig = HebtuHeaderFooterConfig()
	case "ustc":
		headerConfig = UstcHeaderFooterConfig()
	default: // "cq" or empty
		headerConfig = CQCECHeaderFooterConfig()
	}
	
	// 覆盖页眉页脚距离（使用standard中的值）
	headerConfig.HeaderDistance = standard.PageSetup.HeaderDistance
	headerConfig.FooterDistance = standard.PageSetup.FooterDistance
	
	processor := NewHeaderFooterProcessor(headerConfig)
	// ... 其余代码 ...
}
```

### 步骤5：创建测试用例

```go
// pkg/formatchecker/multischool_test.go
func TestHebtuStandard(t *testing.T) {
	standard := HebtuFormatStandard()
	assert.Equal(t, 1.5, standard.PageSetup.HeaderDistance)
	assert.Equal(t, 1.75, standard.PageSetup.FooterDistance)
}

func TestUstcStandard(t *testing.T) {
	standard := UstcFormatStandard()
	assert.Equal(t, 2.54, standard.PageSetup.MarginTop)
	assert.Equal(t, 3.17, standard.PageSetup.MarginLeft)
}
```

## 📈 验收标准

1. **hebtu模板自检**：从FAIL=19降至FAIL=0
2. **ustc模板自检**：从FAIL=65降至FAIL=0
3. **回归测试**：CQ模板保持100%通过
4. **准确率目标**：真实样本准确率≥95%

## 🎯 优先级

- **P0-立即实现**：hebtu标准配置（步骤1）
- **P0-立即实现**：ustc标准配置（步骤2）
- **P1-本周完成**：format_validator多大学支持（步骤3）
- **P1-本周完成**：DOCXChecker学校选择（步骤4）
- **P2-下周完成**：完整测试套件（步骤5）

## 🔄 下一步行动

1. **立即创建** `pkg/formatchecker/hebtu_standard.go`
2. **立即创建** `pkg/formatchecker/ustc_standard.go`
3. **验证**：用新标准重新验证hebtu/ustc模板
4. **对比**：FAIL项变化统计
5. **迭代**：根据验证结果调整标准配置

---

**参考模板**：
- hebtu: `uploads/local_e2e_hebtu_20261030/hebtu-template.docx`
- ustc: `uploads/local_e2e_ustc_20261030/ustc-template.docx`
- cq: `uploads/cq/template.docx`
