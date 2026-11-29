// Admin UI extension: registers a "Bot" page inside PocketBase's dashboard.
// PocketBase serves this file from /_/extensions.js, so `t`, `store` and
// `watch` are the dashboard's own globals and app.pb already carries the
// superuser token.
//
// State arrives over PocketBase's realtime SSE channel (topic "bot/state"),
// so nothing is polled: QR rotations, reconnects and logouts all push.

const API = "/api/bot";
const TOPIC = "bot/state";
const BROADCAST_TOPIC = "bot/broadcast";

app.routes.superuserOnly("#/bot", () => {
    app.store.title = "Bot";

    const data = store({
        state: null,
        name: "",
        about: "",
        photo: null,
        busy: "",
        loading: true,

        bcText: "",
        bcGroupOnly: false,
        bcGroups: 0,
        bcUsers: 0,
        bcLoaded: false,
        bcResult: null,
    });

    // The server owns the lifecycle; the buttons mirror its phase instead of
    // guessing from socket flags (a stopped client keeps whatsmeow's stale
    // loggedIn flag set).
    const phase = () => data.state?.phase || "stopped";
    const isLoggedIn = () => phase() === "online";
    const isIdle = () => phase() === "stopped";

    function applyState(next) {
        const wasOnline = data.state?.phase === "online";
        data.state = next;
        if (!data.name && next.pushName) data.name = next.pushName;
        if (!wasOnline && next.phase === "online") loadBroadcast();
        data.loading = false;
    }

    function applyProgress(r) {
        data.bcResult = r;
        if (data.busy == "/sending" && r.done >= r.total) {
            data.busy = "";
            app.toasts.success(`Broadcast finished: sent ${r.sent}`);
        }
    }

    async function loadBroadcast() {
        try {
            const p = await app.pb.send(API + "/broadcast");
            data.bcText = p.text;
            data.bcGroupOnly = p.groupOnly;
            data.bcGroups = p.groups;
            data.bcUsers = p.users;
        } catch (err) {
            if (!err.isAbort) app.checkApiError(err);
        }
        data.bcLoaded = true;
    }

    const bcTargets = () => data.bcGroups + (data.bcGroupOnly ? 0 : data.bcUsers);

    function sendBroadcast() {
        const text = data.bcText.trim();
        if (!text) {
            app.toasts.error("Write the message first.");
            return;
        }
        if (!bcTargets()) {
            app.toasts.error("No recipients recorded yet.");
            return;
        }

        const scope = data.bcGroupOnly ? "groups" : "groups and users";
        app.modals.confirm(
            t.div(
                null,
                t.h6({ className: "block txt-center m-b-sm" }, "Send this broadcast?"),
                t.p({ className: "txt-center txt-hint" },
                    `The message goes to ${bcTargets()} ${scope}. This cannot be undone.`),
            ),
            async () => {
                data.busy = "/sending";
                data.bcResult = null;
                try {
                    await app.pb.send(API + "/broadcast", {
                        method: "POST",
                        body: { text, groupOnly: data.bcGroupOnly },
                    });
                } catch (err) {
                    if (!err.isAbort) app.checkApiError(err);
                    data.busy = "";
                }
            },
            null,
            { yesButton: "Send", noButton: "Cancel" },
        );
    }

    async function call(path, body, done) {
        data.busy = path;
        try {
            const next = await app.pb.send(API + path, { method: "POST", body });
            applyState(next);
            app.toasts.success(done);
        } catch (err) {
            if (!err.isAbort) app.checkApiError(err);
        }
        data.busy = "";
    }

    function confirmThen(title, text, yesLabel, fn) {
        app.modals.confirm(
            t.div(
                null,
                t.h6({ className: "block txt-center m-b-sm" }, title),
                t.p({ className: "txt-center txt-hint" }, text),
            ),
            fn,
            null,
            { yesButton: yesLabel, noButton: "Cancel" },
        );
    }

    const start = () =>
        confirmThen(
            "Start the bot?",
            "The bot connects to WhatsApp. If no device is paired yet, a QR code appears below.",
            "Start",
            () => call("/start", undefined, "Bot started"),
        );

    const stop = () =>
        confirmThen(
            "Stop the bot?",
            "The bot disconnects but keeps its session, so starting again needs no QR scan.",
            "Stop",
            () => call("/stop", undefined, "Bot stopped"),
        );

    const logout = () =>
        confirmThen(
            "Log out from WhatsApp?",
            "This unlinks the device from your phone and deletes the local session. You will have to scan a QR code again to use the bot.",
            "Log out",
            () => call("/logout", undefined, "Logged out from WhatsApp"),
        );

    const saveName = () => call("/name", { name: data.name }, "Name saved");
    const saveAbout = () => call("/about", { text: data.about }, "Status text saved");

    async function savePhoto() {
        if (!data.photo) {
            app.toasts.error("Pick an image first.");
            return;
        }
        const body = new FormData();
        body.append("photo", data.photo);

        data.busy = "photo";
        try {
            // multipart, so the SDK's JSON handling can't be used here
            const res = await fetch(app.pb.buildURL(API + "/photo"), {
                method: "POST",
                headers: { Authorization: app.pb.authStore.token },
                body,
            });
            const payload = await res.json().catch(() => ({}));
            // checkApiError only understands Error instances; a bare object
            // would be logged to the console and show nothing to the user.
            if (!res.ok) throw new Error(payload.message || res.statusText);
            applyState(payload);
            data.photo = null;
            document.getElementById("botPhoto").value = "";
            app.toasts.success("Profile picture updated.");
        } catch (err) {
            app.checkApiError(err);
        } finally {
            // always clear the spinner, even if the request hangs and aborts
            data.busy = "";
        }
    }

    let unsubscribe, unsubBroadcast;

    return t.div(
        {
            className: "page",
            async onmount() {
                loadBroadcast();
                // PocketBase closes every realtime connection after 30 minutes;
                // the SDK reconnects and resubscribes on its own.
                unsubscribe = await app.pb.realtime.subscribe(TOPIC, applyState);
                unsubBroadcast = await app.pb.realtime.subscribe(BROADCAST_TOPIC, applyProgress);
            },
            onunmount() {
                unsubscribe?.();
                unsubBroadcast?.();
            },
        },
        t.div(
            { className: "page-content" },
            t.header(
                { className: "page-header" },
                t.nav(
                    { className: "breadcrumbs" },
                    t.div({ className: "breadcrumb-item" }, () => app.store.title),
                ),
                t.div(
                    { className: "page-header-primary-btns" },
                    // one function per button: the renderer does not accept
                    // nested arrays of children
                    () => {
                        if (data.loading || !isIdle()) return;
                        return t.button(
                            {
                                type: "button",
                                className: () => `btn success ${data.busy == "/start" || phase() == "starting" ? "loading" : ""}`,
                                disabled: () => !!data.busy,
                                onclick: start,
                            },
                            t.i({ className: "ri-play-fill", ariaHidden: true }),
                            t.span({ className: "txt" }, "Start"),
                        );
                    },
                    () => {
                        if (data.loading || isIdle()) return;
                        return t.button(
                            {
                                type: "button",
                                className: () => `btn secondary ${data.busy == "/stop" ? "loading" : ""}`,
                                disabled: () => !!data.busy,
                                onclick: stop,
                            },
                            t.i({ className: "ri-stop-fill", ariaHidden: true }),
                            t.span({ className: "txt" }, "Stop"),
                        );
                    },
                    () => {
                        if (data.loading || !isLoggedIn()) return;
                        return t.button(
                            {
                                type: "button",
                                className: () => `btn danger ${data.busy == "/logout" ? "loading" : ""}`,
                                disabled: () => !!data.busy,
                                onclick: logout,
                            },
                            t.i({ className: "ri-logout-box-r-line", ariaHidden: true }),
                            t.span({ className: "txt" }, "Log out"),
                        );
                    },
                ),
            ),
            t.div(
                { className: "wrapper m-b-base" },
                () => {
                    if (data.loading) {
                        return t.div({ className: "block txt-center" }, t.span({ className: "loader lg" }));
                    }

                    return t.div(
                        { className: "grid" },
                        // --- status
                        t.div(
                            { className: "col-lg-12" },
                            t.div(
                                { className: "field" },
                                t.label(null, "Status"),
                                t.div(
                                    { className: "flex gap-10" },
                                    () => {
                                        switch (phase()) {
                                            case "online":
                                                return t.span({ className: "label success" }, "Connected");
                                            case "pairing":
                                                return t.span({ className: "label warning" }, "Waiting for scan");
                                            case "starting":
                                                return t.span({ className: "label warning" }, "Connecting");
                                            default:
                                                return t.span({ className: "label danger" }, "Stopped");
                                        }
                                    },
                                ),
                            ),
                            t.div({ className: "field-help" }, () => "Number: " + (data.state?.jid || "—")),
                            t.div({ className: "field-help" }, () => "Name: " + (data.state?.pushName || "—")),
                        ),
                        // --- pairing QR, pushed by the server as a data URL
                        () => {
                            if (!data.state?.qr) return;
                            return t.div(
                                { className: "col-lg-12" },
                                t.div(
                                    { className: "field" },
                                    t.label(null, "Pair this device"),
                                    t.img({
                                        src: () => data.state.qr,
                                        alt: "QR pairing",
                                        style: "width:288px;height:288px;image-rendering:pixelated",
                                    }),
                                ),
                                t.div(
                                    { className: "field-help" },
                                    "Scan from WhatsApp → Linked devices. The code rotates on its own.",
                                ),
                            );
                        },
                        // --- name, status text and photo, only once logged in.
                        // Each is a sibling function: the renderer flattens
                        // nothing, so one array per parent is all it accepts.
                        () => {
                            if (!isLoggedIn()) return;
                            return t.form(
                                {
                                    className: "col-lg-12",
                                    onsubmit: (e) => {
                                        e.preventDefault();
                                        saveName();
                                    },
                                },
                                t.div(
                                    { className: "fields" },
                                    t.div(
                                        { className: "field" },
                                        t.label({ htmlFor: "botName" }, "Name"),
                                        t.input({
                                            id: "botName",
                                            maxLength: 25,
                                            value: () => data.name,
                                            oninput: (e) => (data.name = e.target.value),
                                        }),
                                    ),
                                    t.div(
                                        { className: "field addon" },
                                        t.button({ type: "submit", className: "btn sm secondary" }, () =>
                                            data.busy == "/name" ? t.span({ className: "loader sm" }) : "Save",
                                        ),
                                    ),
                                ),
                            );
                        },
                        () => {
                            if (!isLoggedIn()) return;
                            return t.form(
                                {
                                    className: "col-lg-12",
                                    onsubmit: (e) => {
                                        e.preventDefault();
                                        saveAbout();
                                    },
                                },
                                t.div(
                                    { className: "fields" },
                                    t.div(
                                        { className: "field" },
                                        t.label({ htmlFor: "botAbout" }, "Status text"),
                                        t.input({
                                            id: "botAbout",
                                            maxLength: 139,
                                            placeholder: "Leave empty to clear",
                                            value: () => data.about,
                                            oninput: (e) => (data.about = e.target.value),
                                        }),
                                    ),
                                    t.div(
                                        { className: "field addon" },
                                        t.button({ type: "submit", className: "btn sm secondary" }, () =>
                                            data.busy == "/about" ? t.span({ className: "loader sm" }) : "Save",
                                        ),
                                    ),
                                ),
                            );
                        },
                        () => {
                            if (!isLoggedIn()) return;
                            return t.div(
                                { className: "col-lg-12" },
                                t.div(
                                    { className: "fields" },
                                    t.div(
                                        { className: "field" },
                                        t.label({ htmlFor: "botPhoto" }, "Profile picture"),
                                        t.input({
                                            id: "botPhoto",
                                            type: "file",
                                            accept: "image/*",
                                            onchange: (e) => (data.photo = e.target.files[0] || null),
                                        }),
                                    ),
                                    t.div(
                                        { className: "field addon" },
                                        t.button({ type: "button", className: "btn sm secondary", onclick: savePhoto }, () =>
                                            data.busy == "photo" ? t.span({ className: "loader sm" }) : "Upload",
                                        ),
                                    ),
                                ),
                                t.div({ className: "field-help" }, "Cropped to a square JPEG, as WhatsApp expects."),
                            );
                        },
                        // --- broadcast, only while WhatsApp is connected: sending
                        // is pointless (and the form would be misleading) when stopped
                        () => {
                            if (!isLoggedIn()) return;
                            return t.div(
                                { className: "col-lg-12" },
                                t.h5({ className: "m-t-base m-b-sm" }, "Broadcast"),
                                t.div(
                                    { className: "field" },
                                    t.label({ htmlFor: "bcText" }, "Message"),
                                    t.textarea({
                                        id: "bcText",
                                        rows: 3,
                                        maxLength: 4096,
                                        placeholder: "Announcement…",
                                        value: () => data.bcText,
                                        oninput: (e) => (data.bcText = e.target.value),
                                    }),
                                ),
                                t.div(
                                    { className: "field" },
                                    t.input({
                                        id: "bcGroupOnly",
                                        type: "checkbox",
                                        className: "switch",
                                        checked: () => data.bcGroupOnly,
                                        onchange: (e) => (data.bcGroupOnly = e.target.checked),
                                    }),
                                    t.label({ htmlFor: "bcGroupOnly" },
                                        t.span({ className: "txt" }, "Groups only"),
                                    ),
                                ),
                                t.div({ className: "field-help" }, () => {
                                    const g = data.bcGroups, u = data.bcGroupOnly ? 0 : data.bcUsers;
                                    return `Sends to ${g + u} chat${g + u == 1 ? "" : "s"}: ${g} group${g == 1 ? "" : "s"} + ${u} user${u == 1 ? "" : "s"}.`;
                                }),
                                () => {
                                    const r = data.bcResult;
                                    if (!r) return;
                                    const finished = r.done >= r.total;
                                    const parts = [`${r.done}/${r.total}`, `${r.sent} sent`, `${r.failed} failed`];
                                    if (r.skipped) parts.push(`${r.skipped} skipped`);
                                    if (r.paused) parts.push(`paused ${r.paused}×`);
                                    return t.div(
                                        { className: `alert ${finished ? "alert-success" : "alert-info"} m-t-sm` },
                                        t.span(null, (finished ? "" : "Sending… ") + parts.join(", ") + "."),
                                    );
                                },
                                t.div(
                                    { className: "flex gap-10 m-t-sm" },
                                    t.button(
                                        {
                                            type: "button",
                                            className: () => `btn secondary ${data.busy == "/sending" ? "loading" : ""}`,
                                            disabled: () => !!data.busy,
                                            onclick: sendBroadcast,
                                        },
                                        t.i({ className: "ri-send-plane-line", ariaHidden: true }),
                                        t.span({ className: "txt" }, "Send broadcast"),
                                    ),
                                ),
                            );
                        },
                    );
                },
            ),
        ),
    );
});

app.store.headerLinks.push({
    href: "#/bot",
    icon: "ri-robot-2-line",
    label: "Bot",
});
