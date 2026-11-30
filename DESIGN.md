---
# gstack: design-md-format=spec
name: fusion-console Pipeline
description: macOS-native ops console — calm, precise, utilitarian; three-pane Finder-like layout with one frosted layer, system-blue accent, zero decoration.
colors:
  primary: "#0A84FF"
  on-primary: "#FFFFFF"
  surface: "#28282A"
  text: "#F5F5F7"
  text-muted: "#98989D"
  accent: "#0A84FF"
  success: "#34C759"
  warning: "#FF9F0A"
  error: "#FF3B30"
typography:
  display:
    fontFamily: -apple-system, "SF Pro Text", "SF Pro Display", "Helvetica Neue", sans-serif
    fontWeight: 700
    fontSize: 1.375rem
    letterSpacing: -0.02em
  body:
    fontFamily: -apple-system, "SF Pro Text", "Helvetica Neue", sans-serif
    fontSize: 0.8125rem
    lineHeight: 1.5
  label:
    fontFamily: -apple-system, "SF Pro Text", "Helvetica Neue", sans-serif
    fontSize: 0.6875rem
    letterSpacing: 0.04em
  mono:
    fontFamily: ui-monospace, "SF Mono", Menlo, monospace
    fontFeature: tnum
rounded:
  sm: 6px
  md: 8px
  lg: 12px
  full: 9999px
spacing:
  xs: 4px
  sm: 8px
  md: 16px
  lg: 24px
  xl: 32px
  2xl: 48px
components:
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    rounded: "{rounded.md}"
  button-primary-hover:
    backgroundColor: "#0071E3"
  input:
    borderColor: "{colors.text-muted}"
    rounded: "{rounded.sm}"
  card:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.lg}"
  nav-link:
    textColor: "{colors.text}"
---

# fusion-console Pipeline — macOS Design System

## Overview

**Creative North Star:** 像原生 Mac 应用 — Finder/Mail 式三栏 master-detail-inspector，冷静、精确、工具感，零装饰。
**Product context:** fusion-console 内部运维控制台（Go 单二进制 + 内嵌 React SPA），商业交付 pipeline（需求 → 报价 → 立项 → 开发 → 验收 → 交付）的操作面；用户是运营/开发者，长时间深色桌面使用。
**Mode per surface:** Dashboard/队列 = Operate；详情/正文 = Read；配置表单 = Operate。
**Reference sites:** macOS Sonoma 系统设置 / Finder / Mail（系统级参照，非网站）。
**Key characteristics:** traffic-light 红绿灯圆点语义、单一毛玻璃层、SF Mono ID/路径、11px 大写节标题、macOS alert 按钮语言（主按钮右下）。

## Colors

**Strategy:** Restrained — macOS 系统色板，杜绝高饱和纯红绿蓝装饰色。
**Light or dark:** dark 为主（控制台默认深色、桌面场景）；light 为辅助（浅色环境/截图/打印）。
YAML 主值为 dark。light 映射：window #F5F5F7 / content #FFFFFF / text #1D1D1F / muted #86868B / accent #007AFF / 语义色不变。window（dark #1E1E20）比 surface 深一档，让分组卡浮起；accent 只用于交互信号（主按钮、选中行、链接、焦点环）和状态 badge，绝不当装饰色块。
语义色只走 traffic-light 圆点 + badge：success #34C759 / warning #FF9F0A / error #FF3B30。

## Typography

SF Pro（系统栈 `-apple-system`）— 这里是 slop-rule 例外：memorable-thing 是"像原生 Mac 应用"，系统栈是唯一能达到 SF Pro 观感且零加载成本的选择；SF Mono（`ui-monospace`）用于 ID、路径、hash、金额等需对齐的数据。display 22px/700/-0.02em（窗口标题、tile 大数字）；Title 15px/600；Body 13px；Footnote 11px；节标题 11px/600 大写字母 + 0.04em 字距（PREPARATION / LEAD SOURCES）。

## Layout

三栏 master-detail-inspector：左 sidebar 源列表 250px（行高 28px，毛玻璃 vibrancy — 全应用唯一模糊层）；中 master 列表 1fr（行高 36-40px，选中态左侧 3px inset 蓝条）；右 inspector 330px（标签字段分组卡 + 右下主按钮）。顶部统一工具栏 52px：红绿灯位 + 标题 + 居中 NSSegmentedControl 模式切换 + 右侧状态 pill。4px 栅格，分组卡内边距 10-14px，行与行 1px 分隔线（--sep）。

## Elevation & Depth

无 glow，无大面积阴影堆叠。深度 = 1px 边框（--card-border）+ 两档阴影：卡片 shadow-card（offset-y 1px blur 2-3px 极弱）、浮层 shadow-float（0 8px 24px，仅 popover/sheet）。毛玻璃 vibrancy 是唯一"材质"：sidebar/工具栏/popover，用 --glass 半透明 + backdrop-blur 18px。

## Shapes

radius 层级：控件/输入 6px（sm）、segmented/按钮 8px（md）、分组卡 10px、窗口/popover 12px（lg）、pill/圆点 9999px（full）。嵌套内圆角 = 外圆角 − 间隙（分组卡内输入 8 = 10 − 2）。

## Components

- **Segmented（NSSegmentedControl）**：模式切换（准备工作/运行中、总览/需求队列/项目任务）；选中段白/灰凸起，整组 8px 圆角。
- **按钮**：primary 蓝底白字右下（macOS alert 语言）；destructive 红字普通按钮（筛掉/解绑）；hover 提亮 4-6%；focus-visible 蓝色焦点环。
- **输入**：6px 圆角，1px --sep 边框，聚焦蓝色 3px 环；密码/路径/服务器字段带 placeholder 示例。
- **traffic-light 圆点**：状态语义（ok/warn/fail），28px 行右缘；配合文字 badge 时圆点冗余但保留（红绿灯直觉）。
- **badge**：blue/green/red/amber/violet，10-11px，圆角 full，浅底深字（dark 反转）。
- **分组卡（inset grouped list）**：10-12px 圆角 + 1px 边框，节标题 11px 大写；行 hover --hover，选中 inset 蓝条。
- **popover**：毛玻璃，锚定触发点带箭头，150ms fade+scale；**sheet**：480px 从工具栏下滑 250ms，backdrop 压暗。
- **pill**：工具栏右侧聚合状态（4/4 就绪 · intake open），green/blue。

## Do's and Don'ts

- Do: 全应用唯一毛玻璃层 = sidebar/工具栏/popover；主按钮永远右下；ID/路径/hash 用 SF Mono；状态用 traffic-light 圆点 + badge 双通道。
- Don't: 渐变 CTA 按钮；glow/大面积阴影；嵌套分组卡；高饱和纯红绿蓝（bg-red-500 类）；SF Pro 以外的装饰字体；图表库图表（Dashboard 用纯 div 漏斗条）。

## Motion

- **Approach:** minimal-functional — 动效只为传达空间关系。
- **Easing:** enter(ease-out) exit(ease-out) move(ease-in-out)
- **Duration:** micro(50-100ms) short(150-250ms) medium(250-400ms) long(400-700ms)
- **The one authored moment:** sheet 从工具栏 250ms 下滑 + backdrop 压暗 — 唯一的"重量感"时刻。

## Decisions Log

| Date | Decision | Rationale |
|------|----------|-----------|
| 2026-11-27 | Initial design system created | Created by /design-consultation based on fusion-console pipeline prototype + user-approved macOS direction (dark YAML primary, light mapped in Colors; SF Pro system stack justified as slop-rule exception) |
