// 远程 MCP 授权（OAuth）的前端纯逻辑：回调地址、回调页的解析、授权页的打开方式。
//
// 为什么回调走我们自己的 SPA：各家授权服务器的 DCR 对 redirect_uri 的限制不一样，
// 但「任意 https 地址」这一档只覆盖 Notion / Linear（实测 2026-12）。
// 飞书、腾讯文档、钉钉只认 localhost 或自家域名，NAS 部署下这条走不通 —— 飞书改用
// Header 凭据（TAT），另外两家不收录，界面上不摆一个点了必然失败的按钮。
//
// 回调页与飞牛的目录授权回调页（lib/fnosAuth）是两条独立的路径，别合并：
// 那一条的参数形状是飞牛定的（status / path / state），这一条是 OAuth 的
// （code / state），而且它不经过 postMessage —— 授权常常在另一台设备上完成。

/** OAuth 回调在应用前缀下的固定路径。 */
export const MCP_CALLBACK_PATH = "/oauth/mcp/callback";

/** 回调地址（绝对）：`<origin><base>/oauth/mcp/callback`。 */
export function mcpCallbackUrl(base: string): string {
  const prefix = base.replace(/\/+$/, "");
  return `${window.location.origin}${prefix}${MCP_CALLBACK_PATH}`;
}

/** 当前 pathname 是不是 MCP 授权回调页。 */
export function isMcpCallbackPath(pathname: string, base: string): boolean {
  const want = `${base.replace(/\/+$/, "")}${MCP_CALLBACK_PATH}`;
  return pathname.replace(/\/+$/, "") === want;
}

export interface McpCallbackQuery {
  /** 授权码；空表示这次回调不是成功授权（用户拒绝 / 服务端报错）。 */
  code: string;
  state: string;
  error: string;
  errorDescription: string;
}

/** 解析回调页的 query。字段名同时认 OAuth 标准（code/state）与 `?error=`。 */
export function readMcpCallback(search: string): McpCallbackQuery {
  const q = new URLSearchParams(search);
  return {
    code: q.get("code") ?? "",
    state: q.get("state") ?? "",
    error: q.get("error") ?? "",
    errorDescription: q.get("error_description") ?? "",
  };
}

/** 这次回调是否拿到了授权码。 */
export function mcpCallbackSucceeded(c: McpCallbackQuery): boolean {
  return !!c.code && !c.error;
}

/**
 * 先占住那个新窗口 —— **必须同步、在第一个 `await` 之前**。
 *
 * 弹窗拦截只看「这一下点击」的用户手势：等 `POST /api/mcp/auth` 回来之后再
 * `window.open` 已经不是手势了，Chrome / Safari 直接返回 null、什么都不发生。
 * 所以先开一张 about:blank，拿到地址之后再把它导航过去（见 `navigateAuthWindow`）。
 *
 * **这里不切 `opener`**：切了之后那张窗口的代理被视作跨域，随后对 `location` 的
 * 赋值会抛 SecurityError（Firefox/Gecko 与部分 WebView 必现），而那正是「新窗口
 * 闪一下就没了」的成因。切断挪到导航之后做。
 *
 * 飞牛 App 的 WebView 里 `window.open` 连手势都不认、一律返回 null —— 那时退回
 * 「把地址渲染成一条真的 `<a target=_blank>`」，让用户自己点那一下，那是真手势。
 */
export function reserveAuthWindow(): Window | null {
  try {
    return window.open("about:blank", "_blank");
  } catch {
    return null;
  }
}

/**
 * 把占位窗口导航到授权页；成功返回 true。
 *
 * 顺序是「**先导航、再尝试切断 opener**」，不能反过来：`win.opener = null` 会让
 * 这张窗口的代理立刻被当成跨域，Gecko 与部分 WebView 上紧接着的
 * `win.location = url` 就抛 SecurityError —— 外层 catch 到再 `close()` 掉，用户
 * 看到的就是「窗口闪一下就没了」。切断失败只当没做成，绝不动那个窗口。
 */
export function navigateAuthWindow(win: Window, url: string): boolean {
  try {
    // replace 而不是 href：占位那张 about:blank 不该留在用户的浏览历史里。
    win.location.replace(url);
  } catch {
    return false;
  }
  try {
    win.opener = null;
  } catch {
    // 跨域之后设不了 opener 是正常的（Chromium 能设、Gecko 会抛），忽略即可。
  }
  return true;
}
