# 论文格式检查系统架构优化方案

## 1. 当前架构分析

### 主要组件
- **FormatParserService** (internal/service/format_parser_service.go): 使用AI（DeepSeek）解析格式规范
- **workflow_format_compliance.go**: 完整的格式合规性工作流检查
- **formatcheck 包**: 核心合规性诊断逻辑
- **verifier 包**: 验证和校对功能
- **templateprofile 包**: 模板配置管理

### 优势
1. **多层架构**：规则提取 → 模板匹配 → 验证 → 合规性检查
2. **AI驱动的格式解析**：支持动态模板规则提取
3. **完整的文档生命周期支持**：从上传到合规性验证的完整工作流
4. **结构化JSON报告**：支持回归测试和自动化评估

### 主要问题
1. **规则耦合性**：所有规则都集中在一个AI解析服务中，导致难以独立测试和维护
2. **缺乏确定性裁决层**：没有基于规则引擎的确定性验证机制
3. **规则可扩展性差**：新格式规则需要修改核心代码
4. **测试覆盖不足**：虽然有单元测试，但整体准确率仍低于95%

## 2. 参考项目架构模式

### 2.1 Specberus (W3C技术报告合规性检查器)
**架构模式**：
- **基于发布的规则对技术报告进行自动化校验**
- **独立的规则编写架构**：每条规则都是可执行的检查项

**借鉴点**：
1. **确定性裁决层**：将规则分解为独立、可测试的组件
2. **规则引擎设计**：每条规则都是独立模块，便于管理和扩展
3. **自动化校验机制**：基于规则集的系统性验证

### 2.2 Thesis Skills (LaTeX论文检查工具)
**架构模式**：
- **零依赖，纯Python**
- **规则包化**：如university-generic就是一套完整的大学论文规则
- **结构化JSON检查报告**：check_format-report.json

**借鉴点**：
1. **规则包设计**：将类似的格式规则组织成可重用的规则包
2. **结构化输出**：标准化检查结果，便于自动化评估
3. **独立规则验证**：每条规则可以独立运行和测试

### 2.3 paper-format-check (DOCX格式只读检查)
**架构模式**：
- **DOM层面处理**：直接操作DOCX的XML结构
- **零依赖检查**：专门检查字号、缩进、行距、页眉、页边距、图题编号

**借鉴点**：
1. **文档对象模型处理**：直接分析文档的内部XML结构
2. **细粒度检查**：针对具体文档属性进行精确检查
3. **零依赖设计**：简化环境，提高可靠性

### 2.4 manulint (Word docx规则检查)
**架构模式**：
- **专注于投稿前规则自查**
- **检查参考文献编号、图片分辨率等**
- **无需API密钥**

**借鉴点**：
1. **规则驱动检查**：专注于特定类型的规则验证
2. **轻量级设计**：无需外部依赖，直接可用
3. **实用验证焦点**：关注实际的投稿要求

## 3. 优化方案

### 3.1 确定性裁决层 (Architecture Enhancement)

#### 3.1.1 规则引擎设计
```go
// internal/core/rules/
// ├── heading_rules.go          // 标题层级规则
// ├── font_rules.go            // 字体相关规则
// ├── spacing_rules.go         // 间距相关规则
// ├── numbering_rules.go       // 编号规则
// ├── image_rules.go           // 图片相关规则
// ├── page_setup_rules.go      // 页面设置规则
// └── comprehensive_rules.go   // 综合规则
```

#### 3.1.2 规则接口定义
```go
type Rule interface {
    Name() string
    Description() string
    Validate(doc Document) (RuleResult, error)
    CanHandle(docType DocumentType) bool
}

// 规则执行引擎
func (e *RuleEngine) Execute(doc Document) (*Report, error) {
    for _, rule := range e.rules {
        if rule.CanHandle(doc.Type) {
            result, err := rule.Validate(doc)
            if err != nil {
                return nil, err
            }
            report.AddResult(result)
        }
    }
    return report, nil
}
```

### 3.2 规则包架构 (Rule Pack Architecture)

#### 3.2.1 标准规则包
```go
// internal/rules/
// ├── university/
// │   ├── generic/                    // 通用大学论文规则
// │   ├── cqu/                         // 重庆大学规则 (使用check_format_rules.go中的模板)
// │   └── other_universities/          // 其他大学规则
// ├── document_types/
// │   ├── thesis/                      // 学位论文规则
// │   ├── article/                     // 学术文章规则
// │   └── report/                      // 报告规则
// └── comprehensive/                  // 综合规则集
```

#### 3.2.2 规则包接口
```go
type RulePackage interface {
    Name() string
    Version() string
    University() string
    DocumentType() string
    GetRules() []Rule
    GetMetadata() map[string]interface{}
}
```

### 3.3 文档对象模型处理层 (Document Model Processing)

#### 3.3.1 DOCX解析器 (参考paper-format-check)
```go
// internal/parser/docx_parser.go
type DOCXParser struct {
    xmlReader *xml.Decoder
    properties *docx.Properties
    styles    map[string]docx.Style
    body      *docx.Body
}

func (p *DOCXParser) ExtractFormattingInfo() (*DocumentModel, error) {
    // 直接解析DOCX的XML结构
    // 提取：字体、字号、行距、页边距、标题层级、图片、表格等
    // 返回结构化的DocumentModel
}
```

#### 3.3.2 DocumentModel结构
```go
type DocumentModel struct {
    // 文档基本信息
    Type string
    Metadata *DocumentMetadata
    
    // 结构信息
    Elements []DocumentElement
    
    // 格式信息
    Formatting *DocumentFormatting
    
    // 内容信息
    Content *DocumentContent
}

type DocumentElement struct {
    Type string
    Properties map[string]interface{}
    Content    string
    Children   []DocumentElement
}
```

### 3.4 规则验证与裁决层 (Rule Validation and Decision)

#### 3.4.1 规则验证器
```go
// internal/rule_validator/
type RuleValidator struct {
    ruleEngine *RuleEngine
    testCases  []*TestCase
}

func (v *RuleValidator) ValidateRule(rule Rule, testCases []*TestCase) (*ValidationReport, error) {
    // 执行规则验证
    // 生成结构化的验证报告
    // 提供回归测试支持
}
```

#### 3.4.2 裁决引擎
```go
// internal/decision_engine/
type DecisionEngine struct {
    ruleEngine *RuleEngine
    config    *DecisionConfig
}

type DecisionConfig struct {
    StrictMode           bool
    AllowableViolations  map[string]int
    OverrideRules       []string
}

func (d *DecisionEngine) MakeDecision(doc Document) (*DecisionResult, error) {
    report, err := d.ruleEngine.Execute(doc)
    if err != nil {
        return nil, err
    }
    
    // 应用裁决逻辑
    result := &DecisionResult{Status: "compliant"}
    
    // 计算总体合规性分数
    result.OverallScore = d.calculateScore(report)
    
    // 应用配置的容忍度
    result.Violations = d.applyTolerance(report.Violations)
    
    return result, nil
}
```

## 4. 实施步骤

### 4.1 阶段1：架构重构 (Week 1-2)

#### 4.1.1 核心组件提取
1. **创建规则引擎** (internal/core/rules/)
   - 定义Rule接口
   - 实现基本规则类
   - 创建规则注册机制

2. **提取文档模型解析** (internal/parser/)
   - 创建DOCX解析器
   - 实现DocumentModel结构
   - 开发格式信息提取器

3. **创建裁决引擎** (internal/decision_engine/)
   - 实现决策逻辑
   - 配置容忍度管理
   - 整合评分系统

#### 4.1.2 迁移现有规则
1. **将check_format_rules.go中的规则转换为独立Rule实现**
2. **保留现有功能，但将其包装在新的规则引擎中**
3. **确保向后兼容性**，不要破坏现有API

### 4.2 阶段2：规则包构建 (Week 3-4)

#### 4.2.1 构建标准规则包
1. **基于check_format_rules.go创建重庆大学规则包**
2. **创建通用的大学论文规则包**
3. **开发其他常见规则包**

#### 4.2.2 实现规则验证
1. **创建规则验证工具**
2. **开发回归测试套件**
3. **建立规则版本管理**

### 4.3 阶段3：优化与测试 (Week 5-6)

#### 4.3.1 性能优化
1. **优化规则执行引擎**
2. **改进文档解析效率**
3. **缓存常见规则的结果**

#### 4.3.2 全面测试
1. **单元测试规则实现**
2. **集成测试规则引擎**
3. **性能测试裁决引擎**
4. **准确性验证（目标95%以上）**

### 4.4 阶段4：部署与监控 (Week 7-8)

#### 4.4.1 系统部署
1. **更新现有API以支持新架构**
2. **保持向后兼容性**
3. **部署监控和告警**

#### 4.4.2 持续改进
1. **收集反馈和错误报告**
2. **优化规则包**
3. **定期更新规则**

## 5. 预期收益

### 5.1 准确率提升
- **规则独立性**：每条规则都可以单独验证和优化
- **细粒度裁决**：更精细的容忍度和规则覆盖
- **基于数据的优化**：通过结构化报告指导规则改进

### 5.2 可维护性提升
- **模块化设计**：规则可以独立开发和部署
- **可测试性**：每条规则都可以单元测试
- **可扩展性**：新规则可以轻松添加

### 5.3 性能改进
- **缓存机制**：常见规则的结果缓存
- **并行处理**：规则可以并行执行
- **智能索引**：基于文档类型的规则索引

## 6. 风险与缓解

### 6.1 风险
1. **规则迁移复杂性**：现有规则可能需要大量改写
2. **性能退化**：新架构可能带来性能开销
3. **测试覆盖不足**：新规则可能缺少全面测试

### 6.2 缓解措施
1. **分阶段实施**：保持现有系统运行，同时逐步迁移
2. **性能基准测试**：确保新系统满足性能要求
3. **全面测试策略**：为每条规则设计测试用例

## 7. 实施建议

### 7.1 技术选择
- **使用现有的Go生态系统工具**
- **保持与现有数据库结构的兼容性**
- **采用微服务架构，便于规则更新**

### 7.2 团队协作
- **建立规则开发团队**
- **创建规则评审流程**
- **开发自动化规则测试**

### 7.3 监控与优化
- **实时监控系统性能**
- **收集准确率指标**
- **定期优化规则**

## 8. 成功指标

1. **准确率**：达到或超过95%
2. **可维护性**：新规则开发时间减少50%
3. **测试覆盖率**：达到80%以上
4. **系统性能**：响应时间保持在现有水平
5. **用户满意度**：减少格式相关的问题报告

---

*This plan is based on the analysis of the existing codebase and the architectural patterns from the referenced projects. The goal is to improve accuracy while maintaining system stability and backward compatibility.*

## 9. 快速开始步骤

### 9.1 立即行动 (下周开始)
1. **创建规则引擎基础骨架** (internal/core/rules/)
2. **提取并迁移check_format_rules.go中的规则**
3. **创建简单的裁决引擎实现**
4. **启动现有系统，确保向后兼容性**

### 9.2 短期目标 (1个月内)
1. **完成规则引擎的基本功能**
2. **建立规则验证框架**
3. **创建基本规则包**
4. **进行初步准确率测试**

### 9.3 长期目标 (3个月内)
1. **完成完整的规则包生态系统**
2. **实现自动化规则更新机制**
3. **建立完整的监控和告警系统**
4. **实现性能优化和扩展**

---

*This optimization plan follows the architectural patterns from Specberus, Thesis Skills, paper-format-check, and manulint, while leveraging the existing system's strengths. The focus is on improving accuracy through modular, testable rules and a deterministic decision-making process.*

## 10. 实施路线图

| 阶段 | 持续时间 | 主要目标 | 交付成果 |
|-------|--------------|-----------|-------------|
| 1. 架构重构 | 2周 | 建立新架构骨架 | 规则引擎，裁决引擎 |
| 2. 规则包构建 | 2周 | 创建规则包系统 | 大学规则包，验证工具 |
| 3. 优化与测试 | 2周 | 优化性能并全面测试 | 性能改进，测试报告 |
| 4. 部署与监控 | 2周 | 部署新系统并监控 | 监控系统，文档 |

## 11. 关键决策

### 11.1 为什么要采用规则引擎
1. **提高准确率**：每条规则都可以独立优化
2. **提高可维护性**：规则可以独立开发和部署
3. **提高可测试性**：每条规则都可以单元测试

### 11.2 为什么要采用规则包
1. **标准化的规则组织**：类似的规则组织在一起
2. **可重用的规则组件**：可以在不同项目中重用
3. **易于扩展**：可以轻松添加新规则

### 11.3 为什么要采用文档模型处理
1. **更精确的格式分析**：直接分析文档的内部结构
2. **更好的性能**：缓存和索引文档模型
3. **更强大的功能**：支持更复杂的格式检查

This plan provides a comprehensive roadmap for improving the paper's format checking accuracy to 95%+ by adopting architectural patterns from the referenced projects while maintaining system stability and backward compatibility.