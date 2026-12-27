import { describe, expect, it } from "vitest";
import {
  formatArgs,
  formatList,
  formatOptionalNumber,
  formatPairs,
  isEnvName,
  parseArgs,
  parseEnvHeaderPairs,
  parseList,
  parseOptionalNumber,
  parsePairs,
  summarize,
  validateDraft,
} from "./mcpForm";
import type { McpServer } from "../transport/types";

describe("parseArgs / formatArgs", () => {
  it("一行一个参数，空行忽略，顺序不变", () => {
    expect(parseArgs("-y\n@playwright/mcp\n\n--headless")).toEqual(["-y", "@playwright/mcp", "--headless"]);
    expect(parseArgs("   \n\n")).toEqual([]);
  });

  it("带空格的参数不会被拆开（这就是不用空格分隔的原因）", () => {
    expect(parseArgs("--config\n/path with space/x.json")).toEqual(["--config", "/path with space/x.json"]);
  });

  it("回填与解析互逆", () => {
    const args = ["-y", "server", "--flag"];
    expect(parseArgs(formatArgs(args))).toEqual(args);
    expect(formatArgs(undefined)).toBe("");
  });
});

describe("parseList / formatList", () => {
  it("一行一项，空行忽略，回填稳定", () => {
    expect(parseList("search\n\n fetch \n")).toEqual(["search", "fetch"]);
    expect(formatList(["search", "fetch"])).toBe("search\nfetch");
    expect(formatList(undefined)).toBe("");
    expect(parseList(formatList(["a", "b"]))).toEqual(["a", "b"]);
  });
});

describe("parseOptionalNumber / formatOptionalNumber", () => {
  it("留空表示不设置，合法数字解析成 number", () => {
    expect(parseOptionalNumber("  ")).toEqual({ invalid: false });
    expect(parseOptionalNumber("30")).toEqual({ value: 30, invalid: false });
    expect(parseOptionalNumber("1.5")).toEqual({ value: 1.5, invalid: false });
    expect(formatOptionalNumber(undefined)).toBe("");
    expect(formatOptionalNumber(30)).toBe("30");
  });

  it("非数字或非正数算非法", () => {
    expect(parseOptionalNumber("abc").invalid).toBe(true);
    expect(parseOptionalNumber("0").invalid).toBe(true);
    expect(parseOptionalNumber("-5").invalid).toBe(true);
    expect(parseOptionalNumber("Infinity").invalid).toBe(true);
  });
});

describe("parseEnvHeaderPairs", () => {
  it("解析 HEADER=ENV_VAR，键按头名规则、值必须是环境变量名", () => {
    const { pairs, invalid } = parseEnvHeaderPairs("X-API-Key=API_KEY\nX-Other=OTHER_VAR");
    expect(pairs).toEqual({ "X-API-Key": "API_KEY", "X-Other": "OTHER_VAR" });
    expect(invalid).toEqual([]);
  });

  it("键名非法、值不是环境变量名或缺等号的行单独报出来", () => {
    const { pairs, invalid } = parseEnvHeaderPairs("Good-Key=GOOD\nBad Name=OK\nX-Key=not-a-var\nnoeq");
    expect(pairs).toEqual({ "Good-Key": "GOOD" });
    expect(invalid).toEqual(["Bad Name=OK", "X-Key=not-a-var", "noeq"]);
  });
});

describe("isEnvName", () => {
  it("只认合法环境变量名", () => {
    expect(isEnvName("GITHUB_TOKEN")).toBe(true);
    expect(isEnvName("_X1")).toBe(true);
    expect(isEnvName("1X")).toBe(false);
    expect(isEnvName("A-B")).toBe(false);
    expect(isEnvName("")).toBe(false);
  });
});

describe("parsePairs", () => {
  it("解析 KEY=VALUE，值里的等号保留", () => {
    const { pairs, invalid } = parsePairs("TOKEN=abc==\nDEBUG=1\n");
    expect(pairs).toEqual({ TOKEN: "abc==", DEBUG: "1" });
    expect(invalid).toEqual([]);
  });

  it("缺等号或键名非法的行单独报出来，不吞掉整段", () => {
    const { pairs, invalid } = parsePairs("GOOD=1\nbad line\n3X=2\n=空键");
    expect(pairs).toEqual({ GOOD: "1" });
    expect(invalid).toEqual(["bad line", "3X=2", "=空键"]);
  });

  it("请求头按 HTTP 规则校验：允许连字符", () => {
    // 这是回归用例：曾经两处共用环境变量那条规则，`X-Tencent-Meeting-Token`
    // 被判成非法，腾讯会议 / 飞书的凭据在界面上根本填不进去。
    const { pairs, invalid } = parsePairs(
      "X-Tencent-Meeting-Token=abc\nX-Lark-MCP-Allowed-Tools=create-doc\nAuthorization=Bearer t",
      "header",
    );
    expect(invalid).toEqual([]);
    expect(pairs["X-Tencent-Meeting-Token"]).toBe("abc");
    expect(pairs["X-Lark-MCP-Allowed-Tools"]).toBe("create-doc");
    expect(pairs.Authorization).toBe("Bearer t");
  });

  it("请求头名带空格或冒号仍然报错（RFC 7230 的 token 不含它们）", () => {
    const { pairs, invalid } = parsePairs("Bad Name=1\nBad:Name=2\nGood-Name=4", "header");
    expect(pairs).toEqual({ "Good-Name": "4" });
    expect(invalid).toEqual(["Bad Name=1", "Bad:Name=2"]);
  });

  it("回填按键名排序，便于对比", () => {
    expect(formatPairs({ B: "2", A: "1" })).toBe("A=1\nB=2");
    expect(formatPairs(undefined)).toBe("");
  });
});

describe("summarize", () => {
  const base: McpServer = { name: "x", scope: "user", type: "stdio", disabled: false, config_path: "" };

  it("stdio 拼命令与参数", () => {
    expect(summarize({ ...base, command: "npx", args: ["-y", "mcp"] })).toBe("npx -y mcp");
  });

  it("远程只给地址", () => {
    expect(summarize({ ...base, type: "http", url: "https://x/mcp" })).toBe("https://x/mcp");
  });

  // 内置服务的 command 是本应用自己的可执行文件路径（`Ensure*MCP` 里的 selfPath()）：
  // 摆出来等于在设置页上写安装位置，用户改不了、看了也没用，截图/录屏时却是泄漏。
  it("内置服务只留文件名，不泄露安装路径", () => {
    expect(summarize({ ...base, builtin: true, command: "/vol1/@appcenter/ClaudeCode/bin/codexui", args: ["mcp-web"] })).toBe("codexui mcp-web");
    // 解析不出目录时（相对路径）原样显示，不做假处理。
    expect(summarize({ ...base, builtin: true, command: "codexui", args: ["mcp-codexui"] })).toBe("codexui mcp-codexui");
  });

  it("用户自己加的服务照旧显示完整命令", () => {
    expect(summarize({ ...base, command: "/opt/tools/run.sh", args: ["--stdio"] })).toBe("/opt/tools/run.sh --stdio");
  });
});

describe("validateDraft", () => {
  it("名字必须符合 mcp__<name>__<tool> 的可用字符", () => {
    expect(validateDraft({ name: "github", type: "stdio", command: "npx", url: "" })).toBe("");
    expect(validateDraft({ name: "", type: "stdio", command: "npx", url: "" })).toBe("name");
    expect(validateDraft({ name: "a b", type: "stdio", command: "npx", url: "" })).toBe("name");
  });

  it("stdio 必须给命令，远程必须是 http(s)", () => {
    expect(validateDraft({ name: "x", type: "stdio", command: " ", url: "" })).toBe("command");
    expect(validateDraft({ name: "x", type: "http", command: "", url: "" })).toBe("url");
    expect(validateDraft({ name: "x", type: "http", command: "", url: "ftp://x" })).toBe("url");
    expect(validateDraft({ name: "x", type: "http", command: "", url: "https://x" })).toBe("");
  });
});
