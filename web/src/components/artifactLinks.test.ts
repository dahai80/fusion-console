import test from "node:test";
import assert from "node:assert/strict";
import { artifactUrl, extractArtifactPaths, linkifyArtifactPaths } from "./artifactLinks.ts";

test("linkifyArtifactPaths rewrites file:// links with Chinese names and spaces", () => {
  const src = "已保存至 [慢三分钟的修表铺.md](file:///Users/kongweibu/Desktop/模型测试探索/local%20file/慢三分钟的修表铺.md)。";
  const out = linkifyArtifactPaths(src);
  const wantPath = "/Users/kongweibu/Desktop/模型测试探索/local file/慢三分钟的修表铺.md";
  assert.equal(out, `已保存至 [慢三分钟的修表铺.md](${artifactUrl(wantPath)})。`);
});

test("linkifyArtifactPaths links plain Unicode paths and preserves backticks", () => {
  const src = "报告在 /Users/alice/reports/市场洞察_20261209.pdf，命令 `cat /Users/alice/reports/raw.txt` 原样保留。";
  const out = linkifyArtifactPaths(src);
  assert.ok(out.includes(`[市场洞察_20261209.pdf](${artifactUrl("/Users/alice/reports/市场洞察_20261209.pdf")})`));
  assert.ok(out.includes("`cat /Users/alice/reports/raw.txt`"));
});

test("extractArtifactPaths collects file://, backticked with spaces, and plain deliverable paths uniquely", () => {
  const src = [
    "见 [洞察报告.pdf](file:///Users/alice/Desktop/%E6%A8%A1%E5%9E%8B/local%20file/%E6%B4%9E%E5%AF%9F%E6%8A%A5%E5%91%8A.pdf)",
    "原始数据：`/Users/alice/Desktop/local file/指标汇总.xlsx`",
    "摘要：~/Desktop/交付中心/结论.md",
    "源码忽略：/Users/alice/repo/main.go",
  ].join("\n");
  const refs = extractArtifactPaths(src);
  assert.deepEqual(
    refs.map((r) => r.path),
    [
      "/Users/alice/Desktop/模型/local file/洞察报告.pdf",
      "/Users/alice/Desktop/local file/指标汇总.xlsx",
      "~/Desktop/交付中心/结论.md",
    ],
  );
  assert.deepEqual(refs.map((r) => r.name), ["洞察报告.pdf", "指标汇总.xlsx", "结论.md"]);
});

test("artifactUrl adds download=1 when requested", () => {
  assert.equal(
    artifactUrl("/Users/a/报告.pdf", true),
    "/api/artifact?path=%2FUsers%2Fa%2F%E6%8A%A5%E5%91%8A.pdf&download=1",
  );
});
