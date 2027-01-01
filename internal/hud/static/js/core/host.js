// Bridge to the native Windows host (internal/desktop). In a normal browser
// every call is a no-op, so the same pages work everywhere.
function bridge() {
    return window.chrome?.webview;
}
/** True when running inside the Actilo desktop window. */
export const isDesktop = Boolean(bridge());
function post(cmd, extra = {}) {
    bridge()?.postMessage(JSON.stringify({ cmd, ...extra }));
}
export const host = {
    /** Start moving the window with the mouse (call on mousedown). */
    drag() { post("drag"); },
    /** Resize the window height and corner radius, in CSS pixels. */
    resize(height, radius) { post("resize", { height: Math.ceil(height), radius: Math.round(radius) }); },
    /** Give the keyboard back to the app the user was working in. */
    release() { post("release"); },
    /** Bring the window to the front and focus it. */
    focus() { post("focus"); },
    /** Open one of Actilo's pages in the default browser (desktop), or a new tab. */
    open(path) {
        const url = new URL(path, location.origin).toString();
        if (bridge())
            post("open", { url });
        else
            window.open(url, "_blank", "noopener");
    },
    /** Open a provider's key page or Actilo's download page. The app opens no other site. */
    openSite(url) {
        if (bridge())
            post("open", { url });
        else
            window.open(url, "_blank", "noopener");
    },
    /** Quit Actilo (engine and windows). */
    quit() { post("quit"); },
};
