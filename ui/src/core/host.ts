// Bridge to the native Windows host (internal/desktop). In a normal browser
// every call is a no-op, so the same pages work everywhere.

interface WebViewBridge {
  postMessage(message: string): void;
}

function bridge(): WebViewBridge | undefined {
  return (window as unknown as { chrome?: { webview?: WebViewBridge } }).chrome?.webview;
}

/** True when running inside the Actilo desktop window. */
export const isDesktop = Boolean(bridge());

function post(cmd: string, extra: Record<string, unknown> = {}): void {
  bridge()?.postMessage(JSON.stringify({ cmd, ...extra }));
}

export const host = {
  /** Start moving the window with the mouse (call on mousedown). */
  drag(): void { post("drag"); },
  /** Resize the window height and corner radius, in CSS pixels. */
  resize(height: number, radius: number): void { post("resize", { height: Math.ceil(height), radius: Math.round(radius) }); },
  /** Give the keyboard back to the app the user was working in. */
  release(): void { post("release"); },
  /** Bring the window to the front and focus it. */
  focus(): void { post("focus"); },
  /** Open one of Actilo's pages in the default browser (desktop), or a new tab. */
  open(path: string): void {
    const url = new URL(path, location.origin).toString();
    if (bridge()) post("open", { url });
    else window.open(url, "_blank", "noopener");
  },
  /** Open a provider's key page or Actilo's download page. The app opens no other site. */
  openSite(url: string): void {
    if (bridge()) post("open", { url });
    else window.open(url, "_blank", "noopener");
  },
  /** Quit Actilo (engine and windows). */
  quit(): void { post("quit"); },
};
