// Spoken replies. The engine reads text aloud through the speech server set
// in ACTILO_TTS_URL (Phonon by default) at POST /api/speak; this plays it.
// A newer message cuts off an older one, so Actilo never talks over itself.
const PREF_KEY = "actilo-speak";
export class Speaker {
    engine;
    audio;
    url = "";
    ctrl;
    last = "";
    lastAt = 0;
    status;
    /** Called with true while audio plays. */
    onSpeaking = () => undefined;
    defaultOn;
    constructor(engine, defaultOn) {
        this.engine = engine;
        this.defaultOn = defaultOn;
    }
    /** The user's choice, remembered per page kind. */
    get enabled() {
        const v = localStorage.getItem(`${PREF_KEY}-${location.pathname}`);
        return v === null ? this.defaultOn : v === "1";
    }
    set enabled(on) {
        localStorage.setItem(`${PREF_KEY}-${location.pathname}`, on ? "1" : "0");
        if (!on)
            this.stop();
    }
    /** True when a speech server is configured and answering. */
    get available() {
        return Boolean(this.status?.tts.configured && this.status.tts.ready);
    }
    async refresh() {
        try {
            this.status = await this.engine.api("/api/speech");
        }
        catch {
            this.status = undefined;
        }
        return this.status;
    }
    /** Read text aloud if speech is on. Repeats within 4 s are ignored. */
    async say(text) {
        const clean = text.trim();
        if (!clean || !this.enabled || !this.available)
            return;
        if (clean === this.last && Date.now() - this.lastAt < 4000)
            return;
        this.last = clean;
        this.lastAt = Date.now();
        this.stop();
        const ctrl = new AbortController();
        this.ctrl = ctrl;
        const headers = { "Content-Type": "application/json" };
        if (this.engine.token)
            headers.Authorization = `Bearer ${this.engine.token}`;
        try {
            const res = await fetch("/api/speak", { method: "POST", headers, body: JSON.stringify({ text: clean }), signal: ctrl.signal });
            if (!res.ok) {
                if (res.status === 502 || res.status === 503)
                    void this.refresh();
                return;
            }
            const blob = await res.blob();
            if (ctrl.signal.aborted)
                return;
            this.url = URL.createObjectURL(blob);
            const audio = new Audio(this.url);
            this.audio = audio;
            audio.addEventListener("playing", () => this.onSpeaking(true));
            audio.addEventListener("ended", () => this.stop());
            audio.addEventListener("error", () => this.stop());
            await audio.play();
        }
        catch {
            this.stop();
        }
    }
    stop() {
        this.ctrl?.abort();
        this.ctrl = undefined;
        if (this.audio) {
            this.audio.pause();
            this.audio = undefined;
            this.onSpeaking(false);
        }
        if (this.url) {
            URL.revokeObjectURL(this.url);
            this.url = "";
        }
    }
}
