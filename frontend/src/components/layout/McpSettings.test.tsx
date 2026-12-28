import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { McpSettings } from "./McpSettings";
import { SystemDialogs } from "../common/SystemDialogs";
import { useMcpStore } from "../../store/useMcpStore";
import { useAppStore } from "../../store/useAppStore";

const apiFetch = vi.fn();
vi.mock("../../lib/runtime", () => ({
  apiFetch: (path: string, init?: unknown) => apiFetch(path, init),
}));

const PAYLOAD = {
  user: [
    {
      name: "github",
      scope: "user",
      type: "stdio",
      command: "npx",
      args: ["-y", "server-github"],
      disabled: false,
      config_path: "/codex/config.toml",
    },
  ],
  project: [
    {
      name: "old",
      scope: "project",
      type: "http",
      url: "https://example.com/mcp",
      disabled: true,
      config_path: "/data/ws/.codex/config.toml",
    },
  ],
  project_root: "/data/ws",
  user_path: "/codex/config.toml",
  project_path: "/data/ws/.codex/config.toml",
};

function seedWorkspaces(paths: string[], names: Record<string, string> = {}) {
  useAppStore.setState({
    workspaces: paths.map((path) => ({ path, name: names[path] ?? path.split("/").pop() ?? path, last_used: "", exists: true })),
  });
}

function switchTab(name: RegExp) {
  fireEvent.click(screen.getByRole("tab", { name }));
}

function setup(cwd = "/data/ws") {
  useMcpStore.setState({ cwd: "", data: { user: [], project: [], project_root: "", user_path: "", project_path: "" }, probes: {}, error: null, busy: false, probing: null });
  seedWorkspaces(["/data/ws"]);
  render(
    <>
      <SystemDialogs />
      <McpSettings cwd={cwd} />
    </>,
  );
}

beforeEach(() => {
  apiFetch.mockReset();
  apiFetch.mockImplementation((path: string) => {
    if (path.startsWith("/api/search")) {
      return Promise.resolve({
        base_url: "https://api.deepseek.com/v1/tools",
        search_count: 10,
        search_api_key_set: false,
        search_api_key_masked: "",
        attached: false,
        server_name: "codexui-web",
        command: "/bin/codexui",
        mcp_supported: true,
      });
    }
    return Promise.resolve(PAYLOAD);
  });
});

describe("McpSettings", () => {
  it("拆成内置 MCP 与已添加 MCP 两个页签：默认内置页，切换后只渲染当前页", async () => {
    setup();
    const builtinTab = screen.getByRole("tab", { name: /内置 MCP/ });
    const addedTab = screen.getByRole("tab", { name: /已添加 MCP/ });
    expect(builtinTab).toHaveAttribute("aria-selected", "true");
    expect(addedTab).toHaveAttribute("aria-selected", "false");
    expect(await screen.findByRole("button", { name: /内置搜索/ })).toBeInTheDocument();
    expect(screen.queryByText("github")).toBeNull();
    expect(screen.queryByRole("heading", { name: "用户级" })).toBeNull();

    switchTab(/已添加 MCP/);
    expect(addedTab).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByText("github")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /内置搜索/ })).toBeNull();
    expect(screen.getByRole("heading", { name: "用户级" })).toBeInTheDocument();

    switchTab(/内置 MCP/);
    expect(builtinTab).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByText("github")).toBeNull();
  });

  // 「添加」是这一页唯一的整体动作：正文里三个分组随时会长过一屏，动作钉在正文
  // 顶部等于滚下去之后要翻回来才能加一条。与模型页的保存同一个位置、同一个理由。
  it("「添加」在页头右侧，正文里不再有一份", async () => {
    setup();
    await screen.findByRole("button", { name: /内置搜索/ });
    const add = screen.getByRole("button", { name: /添加/ });
    expect(add.closest("header")).not.toBeNull();
    // 正文（滚动区）里没有第二个「添加」。
    const scroller = document.querySelector(".dsh-scroll") as HTMLElement;
    expect(within(scroller).queryByRole("button", { name: /添加/ })).toBeNull();
    // 点页头那颗照样能开编辑弹窗。
    fireEvent.click(add);
    expect(screen.getByRole("dialog", { name: "MCP 服务" })).toBeInTheDocument();
  });

  // 右侧那圈空白：右内边距必须给在**滚动容器自己**身上，不能留在外层
  // `SETTINGS_PANE_FLEX`（那里写 px-4 md:px-8 的话，滚动条会停在离面板右沿
  // 16/32px 处，看着像内容右边多画了一条空白）。
  it("右内边距长在滚动容器上，滚动条贴着面板右沿", async () => {
    setup();
    await screen.findByRole("button", { name: /内置搜索/ });
    const scroller = document.querySelector(".dsh-scroll") as HTMLElement;
    const classes = scroller.className.split(/\s+/);
    expect(classes).toContain("pr-4");
    expect(classes).toContain("md:pr-8");
  });

  // 内置增强（服务名 `codexui`）这一块只回答「这是个啥」：服务由启动流程维护、
  // 开关在下面的用户级列表里，所以它没有启停/编辑，也没有表单。折叠形态与上面
  // 几块内置能力保持一致（默认收起），否则这一排里它的样子像是贴错了位置。
  //
  // **标题不跟着当前那些工具起名**：这条服务现在装着自动化任务 + 交付文件声明，
  // 以后还会继续加，标题跟着工具名走就得每加一个改一次。
  it("内置增强是同款折叠块：默认收起，逐条说明它给模型补了什么", async () => {
    setup();
    await screen.findByRole("button", { name: /内置搜索/ });
    const card = document.querySelector('[data-mcp-card="codexui"]') as HTMLElement;
    expect(card).not.toBeNull();
    const header = within(card).getByRole("button", { name: /内置增强/ });
    // 收起态：一行标题，正文不渲染（与内置搜索、内置浏览器一致）。
    // 摘要留空——服务名 codexui 在下面的用户级列表里已经出现过一次，
    // 而这张卡上用户改不了任何东西。
    expect(header).toHaveAttribute("aria-expanded", "false");
    expect(card).not.toHaveTextContent(/到点由本应用把消息发进指定的对话/);
    expect(card).not.toHaveTextContent(/轮末那张/);
    expect(card).not.toHaveTextContent(/历史对话/);
    expect(card).not.toHaveTextContent(/自定义运行时工具/);

    fireEvent.click(header);
    expect(header).toHaveAttribute("aria-expanded", "true");
    // 四条能力都要讲到：自动化任务、交付文件、会话搜索与自定义运行时工具。
    expect(card).toHaveTextContent(/到点由本应用把消息发进指定的对话/);
    expect(card).toHaveTextContent(/交付 N 个文件/);
    expect(card).toHaveTextContent(/会话搜索/);
    expect(card).toHaveTextContent(/历史对话/);
    expect(card).toHaveTextContent(/自定义运行时工具/);
    // 展开后也只有那颗折叠按钮：没有启停、探测、编辑、删除。
    expect(within(card).getAllByRole("button")).toHaveLength(1);
    expect(within(card).queryByRole("button", { name: /启用|停用|探测|编辑|删除/ })).toBeNull();
  });

  it("按作用域列出服务，停用项标注并禁止探测", async () => {
    setup();
    switchTab(/已添加 MCP/);
    expect(await screen.findByText("github")).toBeInTheDocument();
    expect(screen.getByText("npx -y server-github")).toBeInTheDocument();
    expect(screen.getByText("old")).toBeInTheDocument();
    expect(screen.getByText("已停用")).toBeInTheDocument();
    // 停用中的服务没有进程可探测，按钮必须禁用（而不是点了报 409）。
    expect(screen.getAllByRole("button", { name: /探测/ })[1]).toBeDisabled();
  });

  it("请求带上 cwd（项目级配置跟着工作区走）", async () => {
    setup();
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp?cwd=%2Fdata%2Fws", undefined));
  });

  // codexui 自己那条内置服务由 codexui 每次启动写回配置：改完下次启动被覆盖、
  // 删掉下次启动又长回来。所以这一行只留探测与启停，没有编辑/删除。
  it("内置服务只留探测与启停，普通服务照旧有编辑与删除", async () => {
    const builtin = {
      name: "codexui",
      scope: "user",
      type: "stdio",
      command: "/bin/codexui",
      args: ["mcp-codexui"],
      builtin: true,
      disabled: false,
      config_path: "/codex/config.toml",
    };
    apiFetch.mockImplementation((path: string) => {
      if (path.startsWith("/api/search")) {
        return Promise.resolve({
          base_url: "https://api.deepseek.com/v1/tools",
          search_count: 10,
          search_api_key_set: false,
          search_api_key_masked: "",
          attached: false,
          disabled: false,
          server_name: "codexui-web",
          command: "/bin/codexui",
          mcp_supported: true,
        });
      }
      return Promise.resolve({ ...PAYLOAD, user: [...PAYLOAD.user, builtin] });
    });
    setup();
    switchTab(/已添加 MCP/);

    // 内置服务的 command 是本应用自己的可执行文件绝对路径（`selfPath()`），
    // 摘要只留文件名 + 子命令：那串安装位置对用户没有用处，截图/录屏时却是泄漏。
    const summary = await screen.findByText("codexui mcp-codexui");
    expect(summary).toBeInTheDocument();
    expect(screen.queryByText("/bin/codexui mcp-codexui")).toBeNull();
    expect(screen.getByText("内置")).toBeInTheDocument();
    // 按行断言：内置那一行只有探测与停用，没有编辑/删除。
    const row = summary.closest(".rounded-xl") as HTMLElement;
    expect(within(row).getByRole("button", { name: "探测" })).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "停用" })).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "编辑" })).toBeNull();
    expect(within(row).queryByRole("button", { name: "删除" })).toBeNull();
    // 普通服务（github / 项目级的 old）两样都在。
    expect(screen.getAllByRole("button", { name: "编辑" })).toHaveLength(2);
    expect(screen.getAllByRole("button", { name: "删除" })).toHaveLength(2);
  });

  it("项目级配置写到所选工作区，不跟随当前对话", async () => {
    useMcpStore.setState({ cwd: "", data: { user: [], project: [], project_root: "", user_path: "", project_path: "" }, probes: {}, error: null, busy: false, probing: null });
    // 当前对话在 /data/ws，但用户要把服务加到 /data/other。
    seedWorkspaces(["/data/ws", "/data/other"]);
    render(
      <>
        <SystemDialogs />
        <McpSettings cwd="/data/ws" />
      </>,
    );
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp?cwd=%2Fdata%2Fws", undefined));
    switchTab(/已添加 MCP/);

    fireEvent.click(screen.getByRole("button", { name: "工作区" }));
    fireEvent.click(screen.getByRole("option", { name: /other/ }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp?cwd=%2Fdata%2Fother", undefined));

    fireEvent.click(screen.getByRole("button", { name: /添加/ }));
    fireEvent.change(screen.getByPlaceholderText("github"), { target: { value: "mydb" } });
    fireEvent.click(screen.getByRole("button", { name: "作用域" }));
    fireEvent.click(screen.getByRole("option", { name: /项目级/ }));
    fireEvent.change(screen.getByPlaceholderText("npx"), { target: { value: "node" } });
    fireEvent.click(within(screen.getByRole("dialog", { name: "MCP 服务" })).getByRole("button", { name: "保存" }));

    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp", expect.objectContaining({ method: "POST" })));
    // 列表加载也是 POST 之外的 /api/mcp 调用，别取到 GET 那一条。
    const post = apiFetch.mock.calls.find(([path, init]) => path === "/api/mcp" && (init as { method?: string } | null)?.method === "POST");
    expect(JSON.parse((post?.[1] as { body: string }).body).cwd).toBe("/data/other");
  });

  it("添加弹窗里也能选工作区，保存写到所选目录", async () => {
    useMcpStore.setState({ cwd: "", data: { user: [], project: [], project_root: "", user_path: "", project_path: "" }, probes: {}, error: null, busy: false, probing: null });
    seedWorkspaces(["/data/ws", "/data/other"]);
    render(
      <>
        <SystemDialogs />
        <McpSettings cwd="/data/ws" />
      </>,
    );
    await screen.findByRole("button", { name: /内置搜索/ });
    switchTab(/已添加 MCP/);
    await screen.findByText("github");
    fireEvent.click(screen.getByRole("button", { name: /添加/ }));

    const dialog = screen.getByRole("dialog", { name: "MCP 服务" });
    fireEvent.change(within(dialog).getByPlaceholderText("github"), { target: { value: "mydb" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "作用域" }));
    fireEvent.click(screen.getByRole("option", { name: /项目级/ }));
    // 弹窗内的工作区下拉（aria-label 为「目标工作区」，与页面顶部那个区分开）。
    fireEvent.click(within(dialog).getByRole("button", { name: "目标工作区" }));
    fireEvent.click(screen.getByRole("option", { name: /other/ }));
    expect(within(dialog).getByText(/写入 \/data\/other\/\.codex\/config\.toml/)).toBeInTheDocument();
    // 背景列表跟着切到新工作区（加载期间「保存」是禁用的，等它落定再点）。
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp?cwd=%2Fdata%2Fother", undefined));
    fireEvent.change(within(dialog).getByPlaceholderText("npx"), { target: { value: "node" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存" }));

    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp", expect.objectContaining({ method: "POST" })));
    const post = apiFetch.mock.calls.find(([path, init]) => path === "/api/mcp" && (init as { method?: string } | null)?.method === "POST");
    expect(JSON.parse((post?.[1] as { body: string }).body).cwd).toBe("/data/other");
  });

  it("没有工作区时不允许提交项目级服务（否则会白填一遍再吃 400）", async () => {
    useMcpStore.setState({ cwd: "", data: { user: [], project: [], project_root: "", user_path: "", project_path: "" }, probes: {}, error: null, busy: false, probing: null });
    seedWorkspaces([]);
    apiFetch.mockImplementation((path: string) => {
      if (path.startsWith("/api/mcp")) {
        return Promise.resolve({ user: [], project: [], project_root: "", user_path: "", project_path: "" });
      }
      return Promise.resolve(PAYLOAD);
    });
    render(
      <>
        <SystemDialogs />
        <McpSettings cwd="" />
      </>,
    );
    await screen.findByRole("button", { name: /内置搜索/ });
    switchTab(/已添加 MCP/);
    await screen.findByText("还没有用户级服务。");
    fireEvent.click(screen.getByRole("button", { name: /添加/ }));

    fireEvent.change(screen.getByPlaceholderText("github"), { target: { value: "mydb" } });
    fireEvent.click(screen.getByRole("button", { name: "作用域" }));
    fireEvent.click(screen.getByRole("option", { name: /项目级/ }));
    fireEvent.change(screen.getByPlaceholderText("npx"), { target: { value: "node" } });
    fireEvent.click(within(screen.getByRole("dialog", { name: "MCP 服务" })).getByRole("button", { name: "保存" }));

    expect(await screen.findByText(/先选一个工作区，才能添加项目级服务/)).toBeInTheDocument();
    expect(apiFetch).not.toHaveBeenCalledWith("/api/mcp", expect.anything());
  });

  it("表单校验：stdio 缺命令时给出人话提示，不发请求", async () => {
    setup();
    // 等列表加载完（加载期间「添加」是禁用的，点了不会开弹窗）。
    switchTab(/已添加 MCP/);
    await screen.findByText("github");
    fireEvent.click(screen.getByRole("button", { name: /添加/ }));

    const name = screen.getByPlaceholderText("github");
    fireEvent.change(name, { target: { value: "mydb" } });
    // 页面顶部「内置搜索」也有一个「保存」，这里限定在 MCP 编辑弹窗内。
    fireEvent.click(within(screen.getByRole("dialog", { name: "MCP 服务" })).getByRole("button", { name: "保存" }));

    expect(await screen.findByText(/stdio 类型必须填命令/)).toBeInTheDocument();
    expect(apiFetch).not.toHaveBeenCalledWith("/api/mcp", expect.anything());
    expect(screen.getByRole("dialog", { name: "MCP 服务" })).toBeInTheDocument();
  });

  it("列表与对话框显示后端给出的 Codex 配置路径，类型只有 stdio / http", async () => {
    setup();
    switchTab(/已添加 MCP/);
    await screen.findByText("github");
    // 列表页显示 payload 的实际路径。
    expect(screen.getByText("/codex/config.toml")).toBeInTheDocument();
    expect(screen.getByText("/data/ws/.codex/config.toml")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /添加/ }));
    const dialog = screen.getByRole("dialog", { name: "MCP 服务" });
    expect(within(dialog).getByText("写入 /codex/config.toml")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "类型" }));
    expect(screen.getByRole("option", { name: "stdio" })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: "http" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "sse" })).toBeNull();
  });

  it("高级字段只提交非空项，并按 Codex 原生字段名发送", async () => {
    setup();
    switchTab(/已添加 MCP/);
    await screen.findByText("github");
    fireEvent.click(screen.getByRole("button", { name: /添加/ }));
    const dialog = screen.getByRole("dialog", { name: "MCP 服务" });

    fireEvent.change(within(dialog).getByPlaceholderText("github"), { target: { value: "adv" } });
    fireEvent.change(within(dialog).getByPlaceholderText("npx"), { target: { value: "node" } });
    // 高级区默认收起，点开后填写。
    const advanced = within(dialog).getByRole("button", { name: /高级/ });
    expect(advanced).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(advanced);
    expect(advanced).toHaveAttribute("aria-expanded", "true");

    fireEvent.change(within(dialog).getByPlaceholderText("/path/to/workdir"), { target: { value: " /work " } });
    fireEvent.change(within(dialog).getByLabelText("环境变量名（一行一个）"), { target: { value: "A\n\nB" } });
    fireEvent.change(within(dialog).getByPlaceholderText("MCP_TOKEN"), { target: { value: "TOKEN_ENV" } });
    fireEvent.change(within(dialog).getByPlaceholderText("X-API-Key=API_KEY_ENV"), { target: { value: "X-Key=API_KEY" } });
    fireEvent.change(within(dialog).getByPlaceholderText("search"), { target: { value: "t1\nt2" } });
    fireEvent.change(within(dialog).getByPlaceholderText("delete"), { target: { value: "t3" } });
    fireEvent.change(within(dialog).getByPlaceholderText("30"), { target: { value: "10" } });
    fireEvent.change(within(dialog).getByPlaceholderText("60"), { target: { value: "20" } });
    fireEvent.change(within(dialog).getByPlaceholderText("client_id"), { target: { value: "cid" } });
    fireEvent.change(within(dialog).getByPlaceholderText("client_secret"), { target: { value: "csecret" } });
    fireEvent.change(within(dialog).getByPlaceholderText("http://localhost:8080/callback"), { target: { value: "http://localhost:9/cb" } });
    fireEvent.change(within(dialog).getByPlaceholderText("https://example.com/resource"), { target: { value: "https://res.example" } });

    fireEvent.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp", expect.objectContaining({ method: "POST" })));
    const post = apiFetch.mock.calls.find(([path, init]) => path === "/api/mcp" && (init as { method?: string } | null)?.method === "POST");
    const server = JSON.parse((post?.[1] as { body: string }).body).server;
    expect(server).toMatchObject({
      name: "adv",
      type: "stdio",
      command: "node",
      cwd: "/work",
      env_vars: ["A", "B"],
      bearer_token_env_var: "TOKEN_ENV",
      env_http_headers: { "X-Key": "API_KEY" },
      enabled_tools: ["t1", "t2"],
      disabled_tools: ["t3"],
      startup_timeout_sec: 10,
      tool_timeout_sec: 20,
      oauth: { client_id: "cid", client_secret: "csecret", callback_url: "http://localhost:9/cb" },
      oauth_resource: "https://res.example",
    });
    expect(server).not.toHaveProperty("always_load");
  });

  it("高级字段留空时不提交；env_http_headers 的值必须是环境变量名", async () => {
    setup();
    switchTab(/已添加 MCP/);
    await screen.findByText("github");
    fireEvent.click(screen.getByRole("button", { name: /添加/ }));
    const dialog = screen.getByRole("dialog", { name: "MCP 服务" });
    fireEvent.change(within(dialog).getByPlaceholderText("github"), { target: { value: "plain" } });
    fireEvent.change(within(dialog).getByPlaceholderText("npx"), { target: { value: "node" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /高级/ }));

    // 值不是环境变量名 → 拦截并提示。
    fireEvent.change(within(dialog).getByPlaceholderText("X-API-Key=API_KEY_ENV"), { target: { value: "X-Key=not a var" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存" }));
    expect(await screen.findByText(/不是合法的 HEADER=ENV_VAR/)).toBeInTheDocument();
    expect(apiFetch).not.toHaveBeenCalledWith("/api/mcp", expect.anything());

    // 清空后保存：只发核心字段，不带任何高级字段。
    fireEvent.change(within(dialog).getByPlaceholderText("X-API-Key=API_KEY_ENV"), { target: { value: "" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp", expect.objectContaining({ method: "POST" })));
    const post = apiFetch.mock.calls.find(([path, init]) => path === "/api/mcp" && (init as { method?: string } | null)?.method === "POST");
    const server = JSON.parse((post?.[1] as { body: string }).body).server;
    expect(server).toMatchObject({ name: "plain", type: "stdio", command: "node" });
    for (const key of [
      "cwd",
      "env_vars",
      "bearer_token_env_var",
      "env_http_headers",
      "enabled_tools",
      "disabled_tools",
      "startup_timeout_sec",
      "tool_timeout_sec",
      "oauth",
      "oauth_resource",
    ]) {
      expect(server).not.toHaveProperty(key);
    }
  });

  it("编辑时掩码 client_secret 原样回传（沿用旧值），清空则传空串删除", async () => {
    const oauthSrv = {
      name: "oauth-mcp",
      scope: "user",
      type: "http",
      url: "https://oauth.example/mcp",
      oauth: { client_id: "cid", client_secret: "redacted", callback_url: "http://localhost/cb" },
      disabled: false,
      config_path: "/codex/config.toml",
    };
    apiFetch.mockImplementation((path: string) => {
      if (path.startsWith("/api/search")) {
        return Promise.resolve({
          base_url: "https://api.deepseek.com/v1/tools",
          search_count: 10,
          search_api_key_set: false,
          search_api_key_masked: "",
          attached: false,
          server_name: "codexui-web",
          command: "/bin/codexui",
          mcp_supported: true,
        });
      }
      return Promise.resolve({ ...PAYLOAD, user: [...PAYLOAD.user, oauthSrv] });
    });
    setup();
    switchTab(/已添加 MCP/);
    const row = (await screen.findByText("oauth-mcp")).closest(".rounded-xl") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "编辑" }));
    const dialog = screen.getByRole("dialog", { name: "MCP 服务" });
    fireEvent.click(within(dialog).getByRole("button", { name: /高级/ }));
    const secretInput = within(dialog).getByPlaceholderText("client_secret") as HTMLInputElement;
    expect(secretInput.value).toBe("redacted");

    // 不改 secret 直接保存 → 掩码原样回传。
    fireEvent.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp", expect.objectContaining({ method: "POST" })));
    const firstPost = apiFetch.mock.calls.find(([path, init]) => path === "/api/mcp" && (init as { method?: string } | null)?.method === "POST");
    expect(JSON.parse((firstPost?.[1] as { body: string }).body).server.oauth.client_secret).toBe("redacted");

    // 清空 secret 再保存 → 显式传空串（删除）。
    const row2 = (await screen.findByText("oauth-mcp")).closest(".rounded-xl") as HTMLElement;
    fireEvent.click(within(row2).getByRole("button", { name: "编辑" }));
    const dialog2 = screen.getByRole("dialog", { name: "MCP 服务" });
    fireEvent.click(within(dialog2).getByRole("button", { name: /高级/ }));
    fireEvent.change(within(dialog2).getByPlaceholderText("client_secret"), { target: { value: "" } });
    apiFetch.mockClear();
    fireEvent.click(within(dialog2).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp", expect.objectContaining({ method: "POST" })));
    const secondPost = apiFetch.mock.calls.find(([path, init]) => path === "/api/mcp" && (init as { method?: string } | null)?.method === "POST");
    expect(JSON.parse((secondPost?.[1] as { body: string }).body).server.oauth.client_secret).toBe("");
  });
});
