const wails = await import("/wails/runtime.js").catch(() => null);
const hasBackend = Boolean(wails?.Call);
const $ = (id) => document.getElementById(id);

let snapshot = null;
let timeline = [];
let chatFilter = "all";
// The live broadcast's own chat, shown in its own tab and never mixed with
// the room's. A higher session replaces the chat of an earlier broadcast.
let streamChat = { session: 0, state: "idle", entries: [] };
let availability = {};
// Queue items saved to this device ahead of time, by item ID: their state
// ("running", "waiting", "done" or "failed"), progress and error.
let precache = {};
// Files chosen for queue items although they are other files, by item ID.
let substitutes = {};
// playerOpen tells whether this participant's media player is open.
let playerOpen = false;
let hosted = { running: false };
let lastConnectionRequest = null;
let connectionState = "disconnected";
// canUndoPlaylist tells whether this participant's last queue edit can be
// undone; the backend keeps the edits.
let canUndoPlaylist = false;
let draggedPlaylistIndex = -1;
let toastTimer = 0;
let lastToast = { message: "", at: 0 };
let dragDepth = 0;
let activeWheel = null;
let dismissedWheelID = null;
let wheelAnimation = 0;
let wheelServerOffsetMs = 0;
let wheelRotation = 0;
let isScrubbing = false;
let seekCommandPending = false;
let seekReleaseTimer = 0;
let appVersion = "";
let timelineSegments = [];
let timelineSegmentKey = "";
let timelineSegmentsRetryKey = "";
let wheelAudioContext = null;
let wheelSpinOutput = null;
let lastWheelTick = -1;
let lastWheelSoundTime = -Infinity;
let wheelAudioIdleTimer = 0;
let addingPlaylistURL = false;
// What this device lacks to play YouTube links; problem is "" when nothing.
let youtubeSupport = { ytDlp: "", runtime: "", problem: "" };
// The quality of the YouTube link the player shows, from the backend.
let youtubePlaying = { source: "", quality: null };
// The installed yt-dlp and whether a newer release exists.
let ytDlpVersion = null;
let ytDlpVersionError = "";
let ytDlpVersionLoad = null;
let streamingAvailable = false;
// Whether the room's server can ban people.
let bansAvailable = false;
let streamState = { state: "idle", offerId: "", route: "" };
// roomEpoch changes whenever a room is entered or left; asynchronous results
// check it so a reply meant for a room that was left is not applied.
// roomOpen is false outside a room, where late room events are ignored.
let roomEpoch = 0;
let roomOpen = false;
// How closely this participant's own player follows the room (from the backend).
let syncStatus = { state: "idle", driftSeconds: 0 };
let legalInfoLoaded = false;
let legalSourceURL = "";
let updateStatus = null;
let updateNotifiedVersion = "";
const youtubeInfoCache = new Map();
// The wheel is drawn on a canvas, so it cannot inherit the CSS tokens; these
// palettes mirror them instead. Each keeps neighbouring segments in
// different hues, and each theme sets its own label ink.
const wheelThemes = {
  dark: {
    segments: [
      "#2563eb", // Royal Blue
      "#059669", // Emerald Green
      "#d97706", // Amber
      "#dc2626", // Crimson
      "#7c3aed", // Violet
      "#0891b2", // Cyan
      "#ea580c", // Orange
      "#db2777", // Rose
      "#0d9488", // Teal
      "#4f46e5", // Indigo
      "#65a30d", // Lime
      "#c026d3"  // Fuchsia
    ],
    // Every theme labels all of its segments in one light ink over a drop
    // shadow; each palette is dark enough to carry it.
    label: { color: "#ffffff", shadow: "rgba(0, 0, 0, 0.6)" },
    separator: "rgba(255, 255, 255, 0.2)",
    // Lit from the top left: the bezel runs from its first colour to its second.
    bezel: ["#3b3b40", "#1c1c1f"],
    bezelLine: "rgba(255, 255, 255, 0.14)",
    // Pegs, pointer and the winner outline take the theme accent.
    accent: "#0a84ff",
    pointerRim: "#f5f5f7",
    // Washes the segments that did not win.
    dim: "rgba(12, 12, 14, 0.58)",
    empty: "#18181a"
  },
  light: {
    segments: [
      "#4D699B", // muted blue
      "#A97834", // ochre
      "#6E5A8C", // plum
      "#587D5B", // green
      "#B55353", // muted red
      "#4F7E75", // muted teal
      "#B06A3B", // terracotta
      "#5F6B8A", // indigo gray
      "#A85F73", // rose
      "#6F7A3F", // olive
      "#8A6A4F", // umber
      "#3F7A8C"  // cyan
    ],
    label: { color: "#FCFBF9", shadow: "rgba(0, 0, 0, 0.6)" },
    separator: "rgba(255, 255, 255, 0.75)",
    // Lit from the top left: the bezel runs from its first colour to its second.
    bezel: ["#FFFFFF", "#DAD6D0"],
    bezelLine: "rgba(37, 39, 42, 0.16)",
    // Pegs, pointer and the winner outline take the theme accent.
    accent: "#4D699B",
    pointerRim: "#FFFFFF",
    // Washes the segments that did not win.
    dim: "rgba(247, 245, 242, 0.66)",
    empty: "#FFFFFF"
  },
  sage: {
    segments: [
      "#4E7A63", // sage green
      "#BA5220", // terracotta
      "#4A6D7C", // slate blue
      "#8C874A", // olive
      "#7D5875", // mauve
      "#387780", // teal
      "#A86F30", // ochre
      "#5A6585", // indigo gray
      "#A35467", // rose
      "#657A36", // moss
      "#675284", // plum
      "#49784D"  // fern
    ],
    label: { color: "#F2F6EC", shadow: "rgba(0, 0, 0, 0.6)" },
    separator: "rgba(248, 251, 244, 0.7)",
    // Lit from the top left: the bezel runs from its first colour to its second.
    bezel: ["#F8FBF4", "#C6CFBC"],
    bezelLine: "rgba(34, 41, 34, 0.18)",
    // Pegs, pointer and the winner outline take the theme accent.
    accent: "#BA5220",
    pointerRim: "#F8FBF4",
    // Washes the segments that did not win.
    dim: "rgba(226, 231, 220, 0.66)",
    empty: "#E2E7DC"
  },
  midnight: {
    segments: [
      "#1D4ED8", // Deep blue
      "#D97706", // Lighthouse amber
      "#0E7490", // Ocean cyan
      "#DC2626", // Signal red
      "#4338CA", // Deep indigo
      "#059669", // Emerald buoy
      "#C08304", // Maritime gold
      "#7C3AED", // Deep violet
      "#0284C7", // Sky blue
      "#EA580C", // Port orange
      "#0F766E", // Deep teal
      "#BE185D"  // Beacon rose
    ],
    label: { color: "#F0F4F8", shadow: "rgba(0, 0, 0, 0.75)" },
    separator: "rgba(240, 244, 248, 0.18)",
    // Lit from the top left: the bezel runs from its first colour to its second.
    bezel: ["#2A3854", "#101723"],
    bezelLine: "rgba(180, 200, 225, 0.16)",
    // Pegs, pointer and the winner outline take the theme accent.
    accent: "#E5A93C",
    pointerRim: "#F0F4F8",
    // Washes the segments that did not win.
    dim: "rgba(8, 11, 17, 0.6)",
    empty: "#0C1017"
  },
  pine: {
    segments: [
      "#AA8A4E", // Lighthouse brass
      "#2E8B57", // Deep sea green
      "#9C7A3E", // Polished brass
      "#C96767", // Signal red
      "#257A68", // Maritime spruce
      "#7B61FF", // Atlantic dusk
      "#5E9D74", // Sea glass green
      "#A98648", // Burnished brass
      "#2B6CB0", // Deep ocean blue
      "#A3704C", // Teak wood
      "#0EA372", // Emerald beacon
      "#9F5874"  // Coastal heather
    ],
    label: { color: "#E8ECE8", shadow: "rgba(0, 0, 0, 0.75)" },
    separator: "rgba(232, 236, 232, 0.16)",
    // Lit from the top left: the bezel runs from its first colour to its second.
    bezel: ["#323D35", "#141A16"],
    bezelLine: "rgba(232, 236, 232, 0.12)",
    // Pegs, pointer and the winner outline take the theme accent.
    accent: "#C6A15B",
    pointerRim: "#E8ECE8",
    // Washes the segments that did not win.
    dim: "rgba(10, 14, 11, 0.6)",
    empty: "#111713"
  }
};
function wheelTheme() {
  return wheelThemes[document.documentElement.dataset.theme] || wheelThemes.dark;
}
const sunIcon = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.42 1.42M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.42-1.41M17.66 6.34l1.41-1.41"/></svg>';
const moonIcon = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8Z"/></svg>';
const playIcon = '<svg class="play-icon" viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 9 6-9 6V6Z" fill="currentColor" stroke="none"/></svg>';
const pauseIcon = '<svg class="play-icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6v12M15 6v12"/></svg>';

const defaultPreferences = {
  theme: "midnight", confirmEndRoom: true, textScale: 100, compact: false, reduceMotion: false, skipSeconds: 10, wheelSound: true,
  pauseOnLeave: false, endOfFile: "stop", sponsorBlock: true, autoOffer: true, chatOverlay: true, streamCacheLimit: 0, checkUpdates: true, youtubeQualities: {}, youtubeMaxHeight: 0, ytDlpNoticeDismissed: "", name: "", player: "mpv", executable: "",
  playerArgs: "", publicHost: "localhost", listenAddress: ":8999"
};
let preferences = loadPreferences();

function invoke(name, ...args) {
  if (!hasBackend) return Promise.reject(new Error("Faro desktop bridge is not ready"));
  return wails.Call.ByName(`main.Desktop.${name}`, ...args);
}

function showToast(message, type = "success") {
  message = String(message || "Something went wrong");
  const now = Date.now();
  if (message === lastToast.message && now - lastToast.at < 3000) return;
  lastToast = { message, at: now };
  const toast = $("toast");
  if (!toast) return;
  const msgEl = $("toast-message");
  if (msgEl) msgEl.textContent = message;
  const iconEl = $("toast-icon");
  if (iconEl) {
    iconEl.innerHTML = type === "error"
      ? '<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.8"/><path d="M8 5v3.5M8 11.2v.3" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>'
      : '<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M3 8.5L6.5 12L13 4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
  }
  toast.classList.toggle("error", type === "error");
  toast.classList.add("show");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => toast.classList.remove("show"), 3200);
}

// Backend errors are Go error strings, which start in lower case.
// Network failures arrive as system messages; say what they mean instead.
const networkErrors = [
  [/no such host|name resolution|server misbehaving/i, "Couldn't find that server. Check the invite and your internet connection."],
  [/connection refused|actively refused/i, "The server isn't answering. The room may have ended, or its host is offline."],
  [/network is unreachable|no route to host|network is down|unreachable (?:host|network)/i, "Couldn't reach the server. Check your internet connection."],
  [/i\/o timeout|deadline exceeded|timed out|the server stopped responding/i, "The server took too long to answer. Its host may be offline."],
  [/certificate fingerprint mismatch/i, "This server isn't the one the invite was made for. Ask for a new invite."],
  [/connection reset|broken pipe|connection closed|forcibly closed|\bEOF\b/i, "The connection to the server was lost. Try again."],
];
function errorText(error) {
  const raw = String(error?.message || error || "Something went wrong").trim();
  // Other parts, such as players and downloads, have timeouts of their own.
  const known = /connect to Faro server|connection closed|certificate fingerprint mismatch/i.test(raw) && networkErrors.find(([pattern]) => pattern.test(raw));
  if (known) console.warn(raw);
  const text = known ? known[1] : raw;
  return text ? text[0].toUpperCase() + text.slice(1) : "Something went wrong";
}
function showError(error) { showToast(errorText(error), "error"); }

// A busy button ignores repeated presses immediately, but only shows its
// loading state if the task is still running after a moment. Disabling it for
// instant actions made it blink.
async function withButtonLoading(button, task, loadingLabel = "") {
  if (!button || button.dataset.busy === "true") return;
  const label = button.querySelector("span");
  const previousLabel = label?.textContent || "";
  button.dataset.busy = "true";
  button.setAttribute("aria-busy", "true");
  const showLoading = setTimeout(() => {
    button.classList.add("is-loading");
    if (label && loadingLabel) label.textContent = loadingLabel;
  }, 150);
  try { return await task(); }
  finally {
    clearTimeout(showLoading);
    if (label && loadingLabel) label.textContent = previousLabel;
    button.dataset.busy = "false";
    button.classList.remove("is-loading");
    button.removeAttribute("aria-busy");
    if (snapshot) render();
  }
}

function setDisabled(id, disabled) {
  const element = $(id);
  if (element && element.disabled !== Boolean(disabled)) element.disabled = Boolean(disabled);
}

function formatTime(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return "00:00";
  const whole = Math.floor(seconds);
  const hours = Math.floor(whole / 3600);
  const minutes = Math.floor((whole % 3600) / 60);
  const secs = whole % 60;
  if (hours > 0) {
    return `${hours}:${String(minutes).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
  }
  return `${String(minutes).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

function clamp(value, minimum, maximum) {
  return Math.min(maximum, Math.max(minimum, Number(value) || 0));
}

function referenceMedia() {
  const me = self();
  return me?.media || snapshot?.participants?.find((person) => person.media)?.media || null;
}

// A copy may not know its duration yet (a stream still opening), while a
// friend's copy or the queue entry for the same file does. A live broadcast
// has no duration to show: each viewer's player has its own window of it.
function mediaDuration(media) {
  if (!media || media.live) return 0;
  const candidates = [media, ...(snapshot?.participants || []).map((person) => person.media), ...(snapshot?.playlist?.items || []).map((item) => item.media)];
  for (const candidate of candidates) {
    if (candidate !== media && candidate?.fingerprint !== media.fingerprint) continue;
    const duration = Number(candidate?.durationSeconds || 0);
    if (Number.isFinite(duration) && duration > 0) return duration;
  }
  return 0;
}

function playbackDuration() {
  return mediaDuration(referenceMedia());
}

function streamCacheLimit() {
  const value = Number(preferences.streamCacheLimit);
  return [0, -1, 2147483648, 5368709120, 10737418240].includes(value) ? value : 0;
}

// Cached parts of a streamed file, drawn under the played part of the track.
function renderStreamCache() {
  const layer = $("timeline-cache");
  if (!layer) return;
  const ranges = streamState.state === "active" && Array.isArray(streamState.cachedRanges) ? streamState.cachedRanges : [];
  if (!ranges.length) {
    layer.style.background = "";
    return;
  }
  const stops = [];
  for (const [start, end] of ranges) {
    const from = (clamp(start, 0, 1) * 100).toFixed(2), to = (clamp(end, 0, 1) * 100).toFixed(2);
    stops.push(`transparent ${from}%`, `var(--cache-fill) ${from}%`, `var(--cache-fill) ${to}%`, `transparent ${to}%`);
  }
  layer.style.background = `linear-gradient(to right, ${stops.join(", ")})`;
}

// A live broadcast has no timeline to place the position on: the players
// cannot seek in it and play at its live edge, so the bar shows that edge.
function renderPlaybackPosition(projected, duration = playbackDuration()) {
  const live = Boolean(referenceMedia()?.live);
  const displayed = duration > 0 ? clamp(projected, 0, duration) : Math.max(0, projected);
  $("position").value = duration > 0 ? String(displayed) : live ? "1" : "0";
  updateScrubberProgress(live ? 1 : displayed, live ? 1 : duration);
  $("current-time").textContent = live ? "LIVE" : formatTime(displayed);
  describePosition(displayed, duration);
}

// A slider's value is read out in seconds unless it says otherwise.
function describePosition(position, duration = playbackDuration()) {
  const text = duration > 0 ? `${formatTime(position)} of ${formatTime(duration)}` : "";
  if ($("position").getAttribute("aria-valuetext") !== text) $("position").setAttribute("aria-valuetext", text);
}

// What the timeline shows at a time: the skipped segment there, or the chapter.
function segmentTitleAt(seconds) {
  const skipped = timelineSegments.find((segment) => segment.kind !== "chapter" && seconds >= segment.startSeconds && seconds <= (segment.endSeconds || segment.startSeconds));
  if (skipped) return skipped.title || "SponsorBlock segment";
  return timelineSegments.reduce((best, segment) => segment.kind === "chapter" && segment.startSeconds <= seconds &&
    (!best || segment.startSeconds >= best.startSeconds) ? segment : best, null)?.title || "";
}

const timelineRow = document.querySelector(".timeline-control-row");
const timelineTip = $("timeline-tip");
timelineRow.addEventListener("pointermove", (event) => {
  const duration = playbackDuration();
  if (!duration || referenceMedia()?.live) { timelineTip.classList.add("hidden"); return; }
  const bounds = timelineRow.getBoundingClientRect(), x = clamp(event.clientX - bounds.left, 0, bounds.width);
  // The thumb stops with its edge at the track's end, so the slider's range
  // runs between its two centres. Clicking here seeks to exactly this time.
  const thumb = 20, seconds = clamp((x - thumb / 2) / (bounds.width - thumb), 0, 1) * duration;
  const title = segmentTitleAt(seconds);
  timelineTip.querySelector("strong").textContent = formatTime(seconds);
  timelineTip.querySelector("span").textContent = title;
  timelineTip.classList.remove("hidden");
  const half = timelineTip.offsetWidth / 2 + 8;
  timelineTip.style.left = `${clamp(x, half, bounds.width - half)}px`;
});
for (const type of ["pointerleave", "pointercancel"]) timelineRow.addEventListener(type, () => timelineTip.classList.add("hidden"));

function updateScrubberProgress(position = 0, duration = playbackDuration()) {
  const progress = duration > 0 ? clamp(position / duration * 100, 0, 100) : 0;
  $("position").style.setProperty("--range-progress", `${progress}%`);
  document.querySelector(".timeline-control-row")?.style.setProperty("--range-progress", `${progress}%`);
}

function renderTimelineSegments(duration = playbackDuration()) {
  const container = $("timeline-segments");
  if (!container) return;
  if (!duration) {
    container.replaceChildren();
    return;
  }
  container.replaceChildren(...timelineSegments.filter((segment) => Number(segment.startSeconds) >= 0 && Number(segment.startSeconds) <= duration).map((segment) => {
    const marker = document.createElement("span");
    marker.className = `timeline-segment ${segment.kind === "chapter" ? "chapter" : "sponsorblock"}`;
    marker.style.left = `${clamp(Number(segment.startSeconds) / duration * 100, 0, 100)}%`;
    if (segment.kind !== "chapter") {
      const end = clamp(Number(segment.endSeconds || segment.startSeconds) / duration * 100, 0, 100);
      marker.style.width = `${Math.max(0.2, end - Number(segment.startSeconds) / duration * 100)}%`;
    }
    return marker;
  }));
}

function fetchTimelineSegments(key) {
  invoke("TimelineSegments").then((segments) => {
    if (timelineSegmentKey !== key) return;
    timelineSegments = Array.isArray(segments) ? segments : [];
    renderTimelineSegments();
    if (!timelineSegments.some((segment) => segment.kind === "chapter") && timelineSegmentsRetryKey !== key) {
      timelineSegmentsRetryKey = key;
      setTimeout(() => { if (timelineSegmentKey === key) fetchTimelineSegments(key); }, 2000);
    }
  }).catch(() => {});
}

function refreshTimelineSegments() {
  const media = referenceMedia();
  const key = `${selectedSourceURL()}|${media?.fingerprint || ""}|${media?.durationSeconds || 0}`;
  if (key === timelineSegmentKey) {
    renderTimelineSegments();
    return;
  }
  timelineSegmentKey = key;
  timelineSegments = [];
  renderTimelineSegments();
  refreshRateRange();
  if (!media || !hasBackend) return;
  fetchTimelineSegments(key);
}

function projectedPlaybackPosition() {
  if (!snapshot) return 0;
  const playback = snapshot.playback;
  const elapsed = playback.paused ? 0 : Math.max(0, Date.now() - Number(playback.updatedAtUnixMs || Date.now())) / 1000;
  const projected = Math.max(0, Number(playback.positionSeconds || 0) + elapsed * Number(playback.rate || 1));
  const duration = playbackDuration();
  return duration ? clamp(projected, 0, duration) : projected;
}

function releaseScrubber(delay = 650) {
  clearTimeout(seekReleaseTimer);
  seekReleaseTimer = setTimeout(() => {
    isScrubbing = false;
    if (snapshot) render();
  }, delay);
}

function parseArguments(value) {
  const matches = value.match(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g) || [];
  // Quotes group words, wherever they appear: --title="My Movie" becomes
  // --title=My Movie, as a shell would pass it.
  return matches.map((item) => item.replace(/"([^"]*)"|'([^']*)'/g, (_, double, single) => double ?? single));
}

function basename(path) { return String(path).split(/[\\/]/).filter(Boolean).pop() || path; }
function isYouTubeURL(source) { return /^https?:\/\/(?:(?:www\.|m\.|music\.)?youtube\.com|youtu\.be|(?:www\.)?youtube-nocookie\.com)(?:[\/?#:]|$)/i.test(String(source || "").trim()); }
function self() { return snapshot?.participants?.find((person) => person.id === snapshot.selfId); }
// Nothing can be controlled while the room's server is out of reach.
function connected() { return connectionState === "connected"; }
function hasControlRole() { const me = self(); return snapshot?.room?.mode === "collaborative" || me?.role === "owner" || me?.role === "moderator"; }
function canControl() { return connected() && hasControlRole(); }

function normalizeSnapshot(value) {
  if (!value) return null;
  value.participants = Array.isArray(value.participants)
    ? value.participants.filter((person) => person && typeof person === "object").map((person) => ({
      ...person,
      id: typeof person.id === "string" ? person.id : "",
      name: typeof person.name === "string" && person.name ? person.name : "Unknown participant",
      role: typeof person.role === "string" ? person.role : "member",
      availableMedia: Array.isArray(person.availableMedia) ? person.availableMedia : []
    }))
    : [];
  value.playlist ||= { revision: 0, selected: -1, items: [] };
  value.playlist.items = Array.isArray(value.playlist.items) ? value.playlist.items : [];
  value.playback ||= { positionSeconds: 0, paused: true, rate: 1, updatedAtUnixMs: Date.now() };
  value.room ||= { id: "room", mode: "collaborative" };
  return value;
}

function loadPreferences() {
  try { return { ...defaultPreferences, ...JSON.parse(localStorage.getItem("faro.preferences") || "{}") }; }
  catch (_) { return { ...defaultPreferences }; }
}

function savePreferences(values = {}) {
  preferences = { ...preferences, ...values };
  localStorage.setItem("faro.preferences", JSON.stringify(preferences));
  applyPreferences();
}

function applyPreferences() {
  const systemDark = matchMedia("(prefers-color-scheme: dark)").matches;
  const resolved = preferences.theme === "system" ? (systemDark ? "dark" : "light") : preferences.theme;
  const isDark = resolved === "dark" || resolved === "midnight" || resolved === "pine";
  // data-theme carries the resolved theme, never the preference, so styles.css
  // defines each palette once. Every palette is keyed on this attribute, so it
  // is written only when it actually changes: a redundant write restyles the
  // whole document.
  const root = document.documentElement;
  if (root.dataset.theme !== resolved) root.dataset.theme = resolved;
  const colorScheme = isDark ? "dark" : "light";
  if (root.style.colorScheme !== colorScheme) root.style.colorScheme = colorScheme;
  document.body.classList.toggle("compact", Boolean(preferences.compact));
  document.body.classList.toggle("reduce-motion", Boolean(preferences.reduceMotion));
  const themeButton = $("welcome-theme");
  const themeIcon = themeButton?.querySelector(".theme-btn-icon") || themeButton;
  if (themeIcon && themeIcon.dataset.icon !== colorScheme) {
    themeIcon.dataset.icon = colorScheme;
    themeIcon.innerHTML = isDark ? sunIcon : moonIcon;
  }
  rememberWindowBackground();
  for (const option of document.querySelectorAll("[data-theme-option]")) {
    option.setAttribute("aria-pressed", String(option.dataset.themeOption === preferences.theme));
  }
  root.style.setProperty("--text-scale", String(preferences.textScale / 100));
  $("text-scale").value = String(preferences.textScale);
  $("text-scale")._syncCustomSelect?.();
  $("confirm-end-room").checked = preferences.confirmEndRoom;
  if ($("compact-mode")) $("compact-mode").checked = Boolean(preferences.compact);
  if ($("reduce-motion")) $("reduce-motion").checked = Boolean(preferences.reduceMotion);
  if ($("skip-seconds")) $("skip-seconds").value = preferences.skipSeconds;
  if ($("settings-dialog").open) renderShortcuts();
  document.querySelectorAll(".skip-num").forEach((node) => {
    const label = String(preferences.skipSeconds);
    if (node.textContent !== label) node.textContent = label;
    node.setAttribute("font-size", label.length > 2 ? "6" : "7.5");
  });
  for (const [id, direction] of [["back-ten", "backward"], ["forward-ten", "forward"]]) {
    const button = $(id);
    if (!button) continue;
    button.title = `Skip ${direction} ${preferences.skipSeconds} seconds`;
    button.setAttribute("aria-label", button.title);
  }
  if ($("pause-on-leave")) $("pause-on-leave").checked = Boolean(preferences.pauseOnLeave);
  if ($("end-of-file")) {
    $("end-of-file").value = preferences.endOfFile || "stop";
    $("end-of-file")._syncCustomSelect?.();
  }
  if ($("sponsorblock-enabled")) $("sponsorblock-enabled").checked = preferences.sponsorBlock !== false;
  if ($("youtube-max-quality")) {
    $("youtube-max-quality").value = String(youtubeMaxHeight());
    $("youtube-max-quality")._syncCustomSelect?.();
  }
  if ($("auto-offer-enabled")) $("auto-offer-enabled").checked = preferences.autoOffer !== false;
  if ($("chat-overlay-enabled")) $("chat-overlay-enabled").checked = preferences.chatOverlay !== false;
  if ($("check-updates")) $("check-updates").checked = preferences.checkUpdates !== false;
  if ($("stream-cache-limit")) {
    $("stream-cache-limit").value = String(streamCacheLimit());
    $("stream-cache-limit")._syncCustomSelect?.();
  }
  if ($("wheel-sound-enabled")) $("wheel-sound-enabled").checked = preferences.wheelSound !== false;
}

// The native window paints this colour before the page exists, so the next
// launch starts in the right theme instead of flashing the default dark one.
// On Linux it is also the GTK frame colour under the rounded corners, which
// are the sidebar and toolbar surfaces, so --panel-alt is the colour the
// anti-aliased corner edge must blend into.
let rememberedWindowBackground = "";
function rememberWindowBackground() {
  if (!hasBackend) return;
  let colour = getComputedStyle(document.documentElement).getPropertyValue("--panel-alt").trim().toLowerCase();
  if (!/^#[0-9a-f]{6}$/.test(colour)) {
    const match = getComputedStyle(document.body).backgroundColor.match(/^rgba?\((\d+),\s*(\d+),\s*(\d+)/);
    if (!match) return;
    colour = `#${match.slice(1, 4).map((channel) => Number(channel).toString(16).padStart(2, "0")).join("")}`;
  }
  if (colour === rememberedWindowBackground) return;
  rememberedWindowBackground = colour;
  invoke("SetWindowBackground", colour).catch(() => {});
}

// Window controls mirror the desktop's title bar conventions.
let windowChrome = { buttonsSide: "right", buttons: ["minimize", "maximize", "close"], doubleClick: "toggle-maximize", style: "windows" };
// Space each control style needs: [per button, gap between buttons, outer padding].
const windowControlMetrics = { windows: [46, 0, 0], gnome: [24, 12, 24], kde: [22, 6, 20] };
const maximiseIcon = '<svg viewBox="0 0 12 12" width="10" height="10" aria-hidden="true"><rect x="2" y="2" width="8" height="8" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.3"/></svg>';
const restoreIcon = '<svg viewBox="0 0 12 12" width="10" height="10" aria-hidden="true"><rect x="2" y="4" width="6" height="6" rx="1.2" fill="none" stroke="currentColor" stroke-width="1.3"/><path d="M4.5 4V3.2c0-.66.54-1.2 1.2-1.2h3.1c.66 0 1.2.54 1.2 1.2v3.1c0 .66-.54 1.2-1.2 1.2H8" fill="none" stroke="currentColor" stroke-width="1.3"/></svg>';

async function loadWindowChrome() {
  if (!hasBackend) return;
  try { windowChrome = { ...windowChrome, ...(await invoke("WindowChrome")) }; } catch (_) {}
}

function applyWindowChrome() {
  const controls = document.querySelector(".window-controls");
  const byName = { minimize: $("window-minimise"), maximize: $("window-maximise"), close: $("window-close") };
  const names = (Array.isArray(windowChrome.buttons) ? windowChrome.buttons : []).filter((name) => byName[name]);
  for (const [name, button] of Object.entries(byName)) button.classList.toggle("hidden", !names.includes(name));
  for (const name of names) controls.append(byName[name]);
  const style = windowControlMetrics[windowChrome.style] ? windowChrome.style : "windows";
  const [button, gap, padding] = windowControlMetrics[style];
  document.body.dataset.controlsSide = windowChrome.buttonsSide === "left" ? "left" : "right";
  document.body.dataset.controlsStyle = style;
  const width = names.length ? names.length * button + (names.length - 1) * gap + padding : 0;
  document.documentElement.style.setProperty("--window-controls-width", `${width}px`);
}

function setWindowState(state = {}) {
  const maximised = Boolean(state.maximised || state.fullscreen);
  const button = $("window-maximise");
  if (button.dataset.maximised === String(maximised)) return;
  button.dataset.maximised = String(maximised);
  button.innerHTML = maximised ? restoreIcon : maximiseIcon;
  button.title = maximised ? "Restore" : "Maximize";
  button.setAttribute("aria-label", maximised ? "Restore window" : "Maximize window");
}

function titlebarDoubleClick(event) {
  if (event.target.closest("button, input, select, textarea, a")) return;
  if (windowChrome.doubleClick === "minimize") wails?.Window?.Minimise();
  else if (windowChrome.doubleClick !== "none") wails?.Window?.ToggleMaximise();
}

function hydrateConnectForms() {
  for (const prefix of ["join", "host"]) {
    $(`${prefix}-name`).value = preferences.name;
    $(`${prefix}-player`).value = preferences.player;
    $(`${prefix}-executable`).value = preferences.executable;
    $(`${prefix}-args`).value = preferences.playerArgs;
    $(`${prefix}-player`).addEventListener("change", () => detectPlayer(prefix, true));
    $(`${prefix}-executable`).addEventListener("input", (event) => {
      playerDetectionSequence[prefix]++;
      event.target.dataset.detected = "";
      event.target.classList.remove("player-detected");
      const status = $(`${prefix}-executable-status`);
      status.className = "field-status";
      status.textContent = event.target.value.trim() ? "Using custom location" : "";
    });
    $(`${prefix}-executable-browse`).onclick = () => chooseExecutable(prefix);
  }
  $("host-public").value = preferences.publicHost;
  $("host-listen").value = preferences.listenAddress;
  void detectInstalledPlayers();
}

async function chooseExecutable(prefix) {
  $(`${prefix}-error`).textContent = "";
  try {
    const path = await invoke("ChooseExecutable", $(`${prefix}-player`).value);
    if (!path) return;
    const input = $(`${prefix}-executable`);
    input.value = path;
    input.title = path;
    input.dispatchEvent(new Event("input"));
  } catch (error) { $(`${prefix}-error`).textContent = errorText(error); }
}

async function configurePlayerOptions() {
  if (!hasBackend) return;
  let supported;
  try {
    supported = new Set((await invoke("SupportedPlayers")).map((player) => player.toLowerCase()));
  } catch (_) {
    return;
  }
  for (const prefix of ["join", "host", "settings"]) {
    const select = $(`${prefix}-player`);
    [...select.options].forEach((option) => {
      if (!supported.has(option.value.toLowerCase())) option.remove();
    });
  }
  if (!supported.has(String(preferences.player || "").toLowerCase())) {
    preferences = { ...preferences, player: "mpv", executable: "", playerArgs: "" };
  }
}

const playerDetectionSequence = { join: 0, host: 0, settings: 0 };
function beginPlayerDetection(prefix) {
  const status = $(`${prefix}-executable-status`);
  status.className = "field-status";
  status.textContent = "Looking for player…";
  $(`${prefix}-executable`).classList.remove("player-detected");
  return ++playerDetectionSequence[prefix];
}

// path is where the selected player was found, or "" when it was not.
// force replaces a custom location, as when the player itself changed.
function showDetectedPlayer(prefix, path, force) {
  const input = $(`${prefix}-executable`);
  const status = $(`${prefix}-executable-status`);
  const custom = input.value.trim();
  if (path && (force || !custom || input.dataset.detected || custom === path)) {
    input.value = path;
    input.dataset.detected = path;
    input.classList.add("player-detected");
    status.className = "field-status detected";
    status.textContent = "Detected automatically";
    input.title = path;
  } else if (path) {
    input.dataset.detected = "";
    status.textContent = "Using custom location";
  } else {
    if (force || input.dataset.detected) input.value = "";
    input.dataset.detected = "";
    status.className = "field-status missing";
    status.textContent = input.value.trim() ? "Using custom location" : "Not installed. Install it, or use Browse to choose its executable";
  }
}

async function detectPlayer(prefix, force) {
  const sequence = beginPlayerDetection(prefix);
  let path = "";
  try { path = await invoke("DetectPlayer", $(`${prefix}-player`).value); } catch (_) {}
  if (sequence !== playerDetectionSequence[prefix]) return;
  showDetectedPlayer(prefix, path, force);
}

// Every player is looked for at once. When the selected one is not installed
// and no executable was chosen, the best installed player is selected
// instead, so a first run works without visiting the player settings.
async function detectInstalledPlayers() {
  if (!hasBackend) return;
  const prefixes = ["join", "host"];
  const sequences = Object.fromEntries(prefixes.map((prefix) => [prefix, beginPlayerDetection(prefix)]));
  let detections;
  try { detections = await invoke("DetectPlayers"); }
  catch (_) {
    for (const prefix of prefixes) if (sequences[prefix] === playerDetectionSequence[prefix]) detectPlayer(prefix, false);
    return;
  }
  const installed = new Map(detections.filter((entry) => entry.executable).map((entry) => [entry.player.toLowerCase(), entry.executable]));
  for (const prefix of prefixes) {
    // A player or executable chosen meanwhile takes precedence.
    if (sequences[prefix] !== playerDetectionSequence[prefix]) continue;
    const select = $(`${prefix}-player`);
    let path = installed.get(select.value.toLowerCase()) || "";
    if (!path && !$(`${prefix}-executable`).value.trim()) {
      const best = [...select.options].find((option) => installed.has(option.value.toLowerCase()));
      if (best) {
        select.value = best.value;
        select._syncCustomSelect?.();
        path = installed.get(best.value.toLowerCase());
      }
    }
    showDetectedPlayer(prefix, path, false);
  }
}

// Preferences > Playback chooses the player. In a room the choice switches
// the player at once; outside one it is what the next room starts with. The
// join and host forms follow it either way.
let settingsPlayerBaseline = "";
function settingsPlayerValues() {
  const executable = $("settings-executable");
  return {
    player: $("settings-player").value,
    // A detected location is found again, so only a chosen one is kept.
    executable: executable.dataset.detected ? "" : executable.value.trim(),
    playerArgs: $("settings-args").value.trim()
  };
}

function hydrateSettingsPlayer() {
  const select = $("settings-player");
  select.value = preferences.player;
  if (select.value !== preferences.player) select.value = select.options[0]?.value || "";
  select._syncCustomSelect?.();
  const executable = $("settings-executable");
  executable.value = preferences.executable || "";
  executable.dataset.detected = "";
  $("settings-args").value = preferences.playerArgs || "";
  $("settings-error").textContent = "";
  settingsPlayerBaseline = JSON.stringify(settingsPlayerValues());
  renderSettingsPlayer();
  // Finding the saved player is not a change, unless the user made one
  // meanwhile.
  const sequence = playerDetectionSequence.settings + 1;
  void detectPlayer("settings", false).then(() => {
    if (sequence === playerDetectionSequence.settings) settingsPlayerBaseline = JSON.stringify(settingsPlayerValues());
    renderSettingsPlayer();
  });
}

function renderSettingsPlayer() {
  const inRoom = Boolean(snapshot);
  const changed = JSON.stringify(settingsPlayerValues()) !== settingsPlayerBaseline;
  const button = $("settings-player-apply");
  if (button.dataset.busy !== "true") button.querySelector("span").textContent = inRoom ? "Switch player" : "Save";
  button.disabled = !changed;
  $("settings-player-hint").textContent = inRoom
    ? "The new player opens the current video where the room is, then replaces your current one."
    : "Used the next time you join or host a room.";
}

async function applySettingsPlayer() {
  $("settings-error").textContent = "";
  const values = settingsPlayerValues();
  const executable = $("settings-executable").value.trim();
  const args = parseArguments(values.playerArgs);
  const inRoom = Boolean(snapshot);
  try {
    if (inRoom) await invoke("ChangePlayer", values.player, executable, args);
    else await invoke("PlayerExecutable", values.player, executable);
  } catch (error) {
    $("settings-error").textContent = errorText(error);
    return;
  }
  savePreferences(values);
  if (inRoom && lastConnectionRequest) lastConnectionRequest = { ...lastConnectionRequest, player: values.player, executable, playerArgs: args };
  for (const prefix of ["join", "host"]) {
    $(`${prefix}-player`).value = values.player;
    $(`${prefix}-player`)._syncCustomSelect?.();
    $(`${prefix}-executable`).value = values.executable;
    $(`${prefix}-executable`).dataset.detected = "";
    $(`${prefix}-args`).value = values.playerArgs;
    void detectPlayer(prefix, false);
  }
  settingsPlayerBaseline = JSON.stringify(values);
  renderConnectionInfo();
  const name = $("settings-player").selectedOptions[0]?.textContent || values.player;
  showToast(inRoom ? `Switched to ${name}` : `${name} will be used for the next room`);
}

$("settings-player").addEventListener("change", () => {
  $("settings-error").textContent = "";
  void detectPlayer("settings", true).then(renderSettingsPlayer);
  renderSettingsPlayer();
});
$("settings-executable").addEventListener("input", (event) => {
  playerDetectionSequence.settings++;
  event.target.dataset.detected = "";
  event.target.classList.remove("player-detected");
  const status = $("settings-executable-status");
  status.className = "field-status";
  status.textContent = event.target.value.trim() ? "Using custom location" : "";
  renderSettingsPlayer();
});
$("settings-args").addEventListener("input", renderSettingsPlayer);
$("settings-executable-browse").onclick = () => chooseExecutable("settings");
$("settings-player-apply").onclick = () => withButtonLoading($("settings-player-apply"), applySettingsPlayer, "Switching").catch(showError);

function connectionRequest(prefix, invite) {
  return {
    invite,
    name: $(`${prefix}-name`).value.trim(),
    player: $(`${prefix}-player`).value,
    executable: $(`${prefix}-executable`).value.trim(),
    playerArgs: parseArguments($(`${prefix}-args`).value)
  };
}

function rememberConnectPreferences(prefix) {
  savePreferences({
    name: $(`${prefix}-name`).value.trim(),
    player: $(`${prefix}-player`).value,
    // A detected location is found again on the next start, so only one
    // the user chose is remembered.
    executable: $(`${prefix}-executable`).dataset.detected ? "" : $(`${prefix}-executable`).value.trim(),
    playerArgs: $(`${prefix}-args`).value.trim(),
    publicHost: $("host-public").value.trim(),
    listenAddress: $("host-listen").value.trim()
  });
}

function mediaDirectories() {
  try { return JSON.parse(localStorage.getItem("faro.mediaDirectories") || "[]"); } catch (_) { return []; }
}

function renderMediaDirectories() {
  const container = $("media-directories");
  if (!container) return;
  container.replaceChildren(...mediaDirectories().map((directory) => {
    const row = document.createElement("li");
    const path = document.createElement("span"); path.textContent = directory; path.title = directory;
    const remove = document.createElement("button"); remove.type = "button"; remove.className = "mini-button danger-quiet"; remove.textContent = "Remove";
    remove.onclick = () => {
      localStorage.setItem("faro.mediaDirectories", JSON.stringify(mediaDirectories().filter((item) => item !== directory)));
      renderMediaDirectories();
    };
    row.append(path, remove);
    return row;
  }));
}

async function indexSavedDirectories() {
  for (const directory of mediaDirectories()) {
    try { await invoke("IndexMediaDirectory", directory); } catch (error) { showError(error); }
  }
  await refreshAvailability();
}

async function refreshAvailability() {
  if (!snapshot || !hasBackend) return;
  const epoch = roomEpoch;
  try {
    const [result, chosen] = await Promise.all([invoke("PlaylistAvailability"), invoke("Substitutes").catch(() => ({}))]);
    // A reply for a room that was left meanwhile describes the wrong queue.
    if (epoch !== roomEpoch) return;
    availability = result;
    substitutes = chosen || {};
    if (substituteDialogItem && !substitutes[substituteDialogItem]) $("substitute-dialog").close();
    renderPlaylist();
  } catch (_) {}
  await refreshPrecache();
}

async function refreshPrecache() {
  if (!snapshot || !hasBackend) return;
  const epoch = roomEpoch;
  try {
    const result = await invoke("PrecacheStatuses");
    if (epoch !== roomEpoch) return;
    const previous = precache;
    precache = result || {};
    renderPlaylist();
    // A file that finished precaching is now a local copy.
    const finished = Object.entries(precache).some(([id, cache]) => cache.state === "done" && previous[id]?.state !== "done");
    const removed = Object.entries(previous).some(([id, cache]) => cache.state === "done" && !precache[id]);
    if (finished || removed) refreshAvailability();
  } catch (_) {}
}

// A YouTube link is precached in the quality chosen for it; a file only
// while a friend shares it, or while it streams here.
function canPrecache(item) {
  if (!item) return false;
  if (isYouTubeURL(item.url)) return !youtubeSupport.problem;
  const fingerprint = item.media?.fingerprint || "";
  if (item.url || !fingerprint.startsWith("file-v1:") || availability[item.id]) return false;
  return (snapshot?.streamOffers || []).some((offer) => offer.media?.fingerprint === fingerprint && (
    offer.providerId !== snapshot.selfId || offer.id === streamState.offerId && streamState.state === "active"
  ));
}

async function startPrecache(item) {
  try {
    if (isYouTubeURL(item.url)) await invoke("SetYouTubeQuality", item.url, savedYouTubeQuality(item.url));
    await invoke("PrecacheItem", item.id);
    showToast("Precaching started");
  } catch (error) { showError(error); }
  refreshPrecache();
}

async function cancelPrecache(id) {
  try {
    await invoke("CancelPrecache", id);
    showToast("Precache cancelled");
  } finally { await refreshPrecache(); }
}

function precacheLabel(cache) {
  if (!cache) return "";
  const percent = `${Math.floor((Number(cache.progress) || 0) * 100)}%`;
  if (cache.state === "running") return `Precaching · ${percent}`;
  if (cache.state === "waiting") return `Precache waiting · ${percent}`;
  if (cache.state === "failed") return "Precache failed";
  return "Precached";
}

async function refreshStreamingSupport() {
  if (!snapshot || !hasBackend) return;
  const epoch = roomEpoch;
  let available = false, bans = false;
  try { [available, bans] = (await Promise.all([invoke("StreamingAvailable"), invoke("BansAvailable")])).map(Boolean); } catch (_) {}
  if (epoch !== roomEpoch) return;
  streamingAvailable = available;
  bansAvailable = bans;
  if (snapshot) render();
}

// The backend looks for missing tools again on every check, so installing
// one shows up without restarting Faro.
async function refreshYouTubeSupport() {
  if (!hasBackend) return;
  try { youtubeSupport = { ytDlp: "", runtime: "", problem: "", ...(await invoke("YouTubeSupport")) }; }
  catch (_) { return; }
  const hint = $("stream-input-hint");
  updateStreamHint();
  hint.classList.toggle("warning", Boolean(youtubeSupport.problem));
  hint.replaceChildren(youtubeSupport.problem ? `${errorText(youtubeSupport.problem)}.` : `YouTube links play through yt-dlp with ${youtubeSupport.runtime}.`);
  if (youtubeSupport.problem) {
    const help = document.createElement("button");
    help.type = "button";
    help.className = "inline-link";
    help.textContent = "How to install";
    const url = youtubeSupport.ytDlp ? "https://github.com/yt-dlp/yt-dlp/wiki/EJS" : "https://github.com/yt-dlp/yt-dlp/wiki/Installation";
    help.onclick = () => wails?.Browser?.OpenURL(url).catch(showError);
    hint.append(" ", help);
  }
  if (snapshot) renderPlaylist();
  void refreshYtDlpVersion();
}

function render() {
  if (!snapshot) return;
  document.body.classList.add("room-connected");
  $("connect-view").classList.add("hidden");
  $("room-view").classList.remove("hidden");
  const me = self(), allowed = canControl();

  renderRoomModeButton();
  renderOpenPlayer();

  const media = me?.media || snapshot.participants.find((person) => person.media)?.media;
  // Position and speed are not shared in a live broadcast; only play/pause.
  const live = Boolean(media?.live);
  for (const id of ["pause", "position", "back-ten", "forward-ten", "add-file", "empty-add-file", "empty-url", "empty-playlist", "source-files", "source-folder", "source-playlist", "add-folder", "add-stream-btn", "add-playlist", "shuffle-playlist", "shuffle-all", "load-playlist-file", "clear-playlist", "spin-wheel", "wheel-spin-again", "previous-media", "next-media"]) setDisabled(id, !allowed);
  setDisabled("add-playlist", !allowed || addingPlaylistURL);
  if (live) for (const id of ["back-ten", "forward-ten"]) setDisabled(id, true);

  const title = media?.title || "No media loaded";
  $("media-title").textContent = displayTitle(title);
  $("media-title").title = title;
  renderMediaKind(media);
  renderStreamCache();
  renderSyncBadge(media);

  const playback = snapshot.playback;
  const duration = mediaDuration(media);
  const hasDuration = duration > 0;
  const position = $("position");
  position.max = hasDuration ? String(duration) : "1";
  position.disabled = !allowed || !hasDuration;
  timelineRow.title = live ? "A live broadcast plays at its live edge" : "";
  if (!isScrubbing) renderPlaybackPosition(projectedPlaybackPosition(), duration);
  $("duration").textContent = hasDuration ? formatTime(duration) : live ? "" : "--:--";
  refreshTimelineSegments();

  const pauseBtn = $("pause");
  const pauseState = playback.paused ? "paused" : "playing";
  if (pauseBtn.dataset.state !== pauseState) {
    pauseBtn.dataset.state = pauseState;
    pauseBtn.innerHTML = playback.paused ? playIcon : pauseIcon;
    pauseBtn.setAttribute("aria-label", playback.paused ? "Play" : "Pause");
  }

  updateRateControl(playback.rate || 1);
  const selectedMedia = snapshot.playlist.items?.[snapshot.playlist.selected]?.media;
  renderParticipants(selectedMedia?.fingerprint ? selectedMedia : media);
  renderPlaylist();
  renderServerStatus();
  renderConnectionInfo();
}

const playbackRates = [0.25, 0.5, 0.75, 1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4];
const rateStep = 0.1;
// The backend reports the speeds the room and this participant's player
// support; until it answers, the protocol range is assumed.
let rateRange = { min: 0.25, max: 4, supported: true };
function rateLabel(value) { return `${Number(value.toFixed(2))}×`; }

// The speed menu lists the standard rates. A rate set elsewhere (for example
// in a participant's own player) gets a temporary entry so it still shows.
function updateRateControl(rate) {
  const value = Number(rate) || 1;
  const control = $("playback-rate");
  const key = String(Number(value.toFixed(2)));
  control.querySelectorAll("option[data-custom]").forEach((option) => { if (option.value !== key) option.remove(); });
  if (![...control.options].some((option) => option.value === key)) {
    const option = new Option(rateLabel(value), key);
    option.dataset.custom = "true";
    const next = [...control.options].find((candidate) => Number(candidate.value) > value);
    control.insertBefore(option, next || null);
  }
  if (control.value !== key) control.value = key;
  control.dataset.value = key;
  for (const option of control.options) option.disabled = Number(option.value) < rateRange.min || Number(option.value) > rateRange.max;
  const live = Boolean(referenceMedia()?.live);
  const unavailable = !canControl() || !rateRange.supported || live;
  control.disabled = unavailable;
  $("rate-decrease").disabled = unavailable || value <= rateRange.min + 1e-9;
  $("rate-increase").disabled = unavailable || value >= rateRange.max - 1e-9;
  const title = live ? "Speed is not shared in a live broadcast" : rateRange.supported ? "Playback speed" : "This media player cannot change playback speed";
  control.title = title;
  control.parentElement.title = title;
  control._syncCustomSelect?.();
}

// Fine steps between the presets, rounded so repeated steps never drift.
function nudgePlaybackRate(direction) {
  if (!canControl() || !rateRange.supported) return;
  const current = Number($("playback-rate").dataset.value || 1);
  const target = Math.round(clamp(current + direction * rateStep, rateRange.min, rateRange.max) * 100) / 100;
  if (target !== current) invoke("SetRate", target).catch(showError);
}

async function refreshRateRange() {
  if (!hasBackend || !snapshot) return;
  try {
    const next = await invoke("PlaybackRateRange");
    if (next && typeof next.supported === "boolean") rateRange = next;
  } catch (_) {}
  if (snapshot) updateRateControl(snapshot.playback.rate || 1);
}

function stepPlaybackRate(direction) {
  if (!canControl() || !rateRange.supported) return;
  const current = Number($("playback-rate").dataset.value || 1);
  const index = playbackRates.reduce((best, candidate, candidateIndex) => Math.abs(candidate - current) < Math.abs(playbackRates[best] - current) ? candidateIndex : best, 0);
  let next = clamp(index + direction, 0, playbackRates.length - 1);
  // From an in-between speed, the first step lands on the neighbouring preset.
  if (direction > 0 && playbackRates[index] > current) next = index;
  if (direction < 0 && playbackRates[index] < current) next = index;
  const target = clamp(playbackRates[next], rateRange.min, rateRange.max);
  if (target !== current) invoke("SetRate", target).catch(showError);
}

function wheelTargetRotation(wheel) {
  const count = Math.max(1, wheel.items?.length || 0);
  const arc = Math.PI * 2 / count;
  const seed = Number(wheel.visualSeed || 0);
  const jitter = (((seed % 1000) / 999) - 0.5) * arc * 0.34;
  return Number(wheel.turns || 8) * Math.PI * 2 - (Number(wheel.winner || 0) + 0.5) * arc - jitter;
}

// The wheel is composited from cached layers, so an animation frame only
// copies bitmaps: a fixed base (drop shadow and bezel), the rotating face
// (segments, labels and pegs), a fixed overlay (shading and axle hole) and the
// pointer. Redrawing every segment and shadowed label per frame was expensive
// with CPU rendering. Geometry is expressed against a 1000px reference wheel
// and scaled to the real size.
const wheelFaceCache = { key: "", canvas: null };
const wheelFrameCache = { key: "", base: null, overlay: null, pointer: null };
const wheelGeometry = { radius: 470, bezel: 20, peg: 6, hole: 18, pivot: 36, head: 22, tip: 84 };
const wheelFont = '-apple-system, BlinkMacSystemFont, system-ui, "Segoe UI", Roboto, sans-serif';

function wheelCanvasSize(canvas) {
  const cssSize = canvas.clientWidth || 350;
  const size = Math.max(200, Math.min(1400, Math.round(cssSize * (window.devicePixelRatio || 1))));
  if (canvas.width !== size) {
    canvas.width = size;
    canvas.height = size;
  }
  return size;
}

// A queue position owns its color. When the count is one more than a
// multiple of the palette, the last segment would repeat the first, which is
// its neighbour on the wheel; it takes the palette's middle color instead.
function wheelSegmentColor(index, count, palette) {
  const size = palette.length;
  if (count > size && index === count - 1 && index % size === 0) return palette[Math.floor(size / 2)];
  return palette[index % size];
}

// Moves a #rrggbb colour towards another by the given amount.
function mixWheelColor(hex, target, amount) {
  const from = parseInt(hex.slice(1), 16), to = parseInt(target.slice(1), 16);
  const channel = (shift) => Math.round(((from >> shift) & 255) * (1 - amount) + ((to >> shift) & 255) * amount);
  return `rgb(${channel(16)}, ${channel(8)}, ${channel(0)})`;
}

// Queue labels are often release file names. The wheel shows the part that
// tells them apart ("Show Name S01E02"); the result line keeps the full name.
function wheelLabelText(label) {
  const text = displayTitle(label);
  return text.match(/^(.*?\bS\d{1,2} ?E\d{1,3})\b/i)?.[1] || text;
}

// A file name as a title: no extension, no dots for spaces, nothing from the
// release tag on. Titles that already read as text only lose the extension.
function displayTitle(label) {
  let text = String(label || "").trim();
  if (text.includes("://")) return text;
  const bare = text.replace(/\.(?:mkv|mp4|m4v|webm|avi|mov|wmv|flv|mpe?g|m2?ts|ts|ogv|ogm|3gp|vob|mp3|flac|m4a|aac|ogg|opus|wav|wma)$/i, "");
  if (/\s/.test(text)) return bare || text;
  text = bare.replace(/[._]+/g, " ").trim() || text;
  const tag = text.search(/ (?:2160p|1440p|1080p|720p|576p|480p|4k|uhd|hdr|x26[45]|h ?26[45]|hevc|av1|web(?:-?dl|rip)?|blu-?ray|bdrip|brrip|dvdrip|remux)\b/i);
  return tag > 0 ? text.slice(0, tag) : text;
}

// Labels of one series all start the same; the wheel drops the words every
// label shares when each keeps something of its own ("S01E02").
// Two files can come down to the same title; then both keep their full names.
function queueTitles(items) {
  const titles = items.map((item) => displayTitle(item.label));
  return titles.map((title, index) => titles.some((other, at) => at !== index && other === title) ? items[index].label : title);
}

function wheelLabelTexts(items) {
  const texts = items.map((item, index) => wheelLabelText(item.label) || `Item ${index + 1}`);
  if (texts.length < 2) return texts;
  const words = texts.map((text) => text.split(" "));
  let shared = 0;
  while (words.every((parts) => parts.length > shared + 1 && parts[shared] === words[0][shared])) shared++;
  return shared ? words.map((parts) => parts.slice(shared).join(" ")) : texts;
}

function fitWheelLabel(ctx, text, width) {
  if (ctx.measureText(text).width <= width) return text;
  let low = 0, high = text.length;
  while (low < high) {
    const middle = (low + high + 1) >> 1;
    if (ctx.measureText(`${text.slice(0, middle).trimEnd()}…`).width <= width) low = middle;
    else high = middle - 1;
  }
  return `${text.slice(0, low).trimEnd()}…`;
}

function wheelSector(ctx, radius, start, end) {
  ctx.beginPath(); ctx.moveTo(0, 0); ctx.arc(0, 0, radius, start, end); ctx.closePath();
}

// resting is the rotation the wheel will stop at; labels are laid out to read
// upright there.
function wheelFace(items, theme, size, highlight, resting) {
  const turn = Math.PI * 2, restingAngle = ((resting % turn) + turn) % turn;
  const key = JSON.stringify([document.documentElement.dataset.theme, size, highlight, restingAngle.toFixed(3), items.map((item) => item.label)]);
  if (wheelFaceCache.key === key && wheelFaceCache.canvas) return wheelFaceCache.canvas;
  const face = wheelFaceCache.canvas || document.createElement("canvas");
  face.width = size;
  face.height = size;
  const ctx = face.getContext("2d");
  const scale = size / 1000, center = size / 2, radius = (wheelGeometry.radius - wheelGeometry.bezel) * scale;
  const count = items.length, arc = Math.PI * 2 / count;
  const colors = items.map((_, index) => wheelSegmentColor(index, count, theme.segments));
  const segmentStart = (index) => -Math.PI / 2 + index * arc;
  ctx.clearRect(0, 0, size, size);
  ctx.save();
  ctx.translate(center, center);

  // A queue position owns its color. The spin seed only affects trajectory,
  // so opening or spinning the same wheel never repaints its segments. Each
  // segment deepens towards the centre and brightens towards the rim.
  colors.forEach((color, index) => {
    const shading = ctx.createRadialGradient(0, 0, 0, 0, 0, radius);
    shading.addColorStop(0, mixWheelColor(color, "#000000", 0.24));
    shading.addColorStop(0.62, color);
    shading.addColorStop(1, mixWheelColor(color, "#ffffff", 0.1));
    wheelSector(ctx, radius, segmentStart(index), segmentStart(index + 1));
    ctx.fillStyle = shading;
    ctx.fill();
  });
  if (count > 1) {
    ctx.beginPath();
    for (let index = 0; index < count; index++) {
      ctx.moveTo(0, 0);
      ctx.lineTo(Math.cos(segmentStart(index)) * radius, Math.sin(segmentStart(index)) * radius);
    }
    ctx.strokeStyle = theme.separator;
    ctx.lineWidth = 2.5 * scale;
    ctx.stroke();
  }

  // The winner stays lit and outlined; every other segment is washed out.
  if (highlight >= 0 && highlight < count) {
    ctx.fillStyle = theme.dim;
    for (let index = 0; index < count; index++) {
      if (index === highlight) continue;
      wheelSector(ctx, radius, segmentStart(index), segmentStart(index + 1));
      ctx.fill();
    }
    ctx.save();
    wheelSector(ctx, radius, segmentStart(highlight), segmentStart(highlight + 1));
    ctx.clip();
    ctx.lineJoin = "round";
    ctx.lineWidth = 14 * scale;
    ctx.strokeStyle = theme.accent;
    ctx.stroke();
    ctx.restore();
  }

  if (count <= 24) {
    // One size for every label: as large as the segments allow, shrinking
    // (down to a floor) until the longest fits before any is shortened.
    const outer = radius - 32 * scale, inner = 70 * scale;
    const texts = wheelLabelTexts(items);
    let fontSize = Math.max(20, Math.min(36, radius / scale * 0.6 * arc * 0.55)) * scale;
    const setFont = () => { ctx.font = `700 ${fontSize}px ${wheelFont}`; };
    setFont();
    const longest = Math.max(...texts.map((text) => ctx.measureText(text).width));
    if (longest > outer - inner) {
      fontSize = Math.max(24 * scale, fontSize * (outer - inner) / longest);
      setFont();
    }
    ctx.textBaseline = "middle";
    texts.forEach((label, index) => {
      const text = fitWheelLabel(ctx, label, outer - inner);
      const angle = segmentStart(index) + arc / 2;
      // Labels that will rest on the left half turn over so none reads upside
      // down there; each still starts from the rim.
      const flipped = Math.cos(angle + restingAngle) < -1e-6;
      ctx.save();
      ctx.rotate(flipped ? angle + Math.PI : angle);
      ctx.textAlign = flipped ? "left" : "right";
      ctx.globalAlpha = highlight >= 0 && index !== highlight ? 0.55 : 1;
      ctx.fillStyle = theme.label.color;
      ctx.shadowColor = theme.label.shadow;
      ctx.shadowBlur = 4 * scale;
      ctx.fillText(text, flipped ? -outer : outer, 0);
      ctx.restore();
    });
  }

  // Pegs sit on the bezel between segments; past a few dozen they would
  // merge into a solid ring.
  if (count > 1 && count <= 60) {
    const pegRadius = (wheelGeometry.radius - wheelGeometry.bezel / 2) * scale, peg = wheelGeometry.peg * scale;
    for (let index = 0; index < count; index++) {
      const x = Math.cos(segmentStart(index)) * pegRadius, y = Math.sin(segmentStart(index)) * pegRadius;
      const shine = ctx.createRadialGradient(x - peg * 0.35, y - peg * 0.35, peg * 0.1, x, y, peg);
      shine.addColorStop(0, mixWheelColor(theme.accent, "#ffffff", 0.45));
      shine.addColorStop(1, theme.accent);
      ctx.save();
      ctx.shadowColor = "rgba(0, 0, 0, 0.4)";
      ctx.shadowBlur = 5 * scale;
      ctx.beginPath(); ctx.arc(x, y, peg, 0, Math.PI * 2);
      ctx.fillStyle = shine;
      ctx.fill();
      ctx.restore();
    }
  }
  ctx.restore();
  wheelFaceCache.key = key;
  wheelFaceCache.canvas = face;
  return face;
}

// The layers that do not turn: the bezel with its drop shadow underneath the
// face, the rim shading and axle hole above it, and the pointer sprite.
function wheelFrame(theme, size) {
  const key = `${document.documentElement.dataset.theme}:${size}`;
  if (wheelFrameCache.key === key) return wheelFrameCache;
  const scale = size / 1000, center = size / 2;
  const outer = wheelGeometry.radius * scale, radius = (wheelGeometry.radius - wheelGeometry.bezel) * scale, hole = wheelGeometry.hole * scale;
  const layer = (name, width = size, height = size) => {
    const canvas = wheelFrameCache[name] || document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    wheelFrameCache[name] = canvas;
    const ctx = canvas.getContext("2d");
    ctx.clearRect(0, 0, width, height);
    return ctx;
  };
  const lit = (ctx, x, y, extent, [light, dark]) => {
    const gradient = ctx.createLinearGradient(x - extent, y - extent, x + extent, y + extent);
    gradient.addColorStop(0, light);
    gradient.addColorStop(1, dark);
    return gradient;
  };

  let ctx = layer("base");
  ctx.save();
  ctx.shadowColor = "rgba(0, 0, 0, 0.3)";
  ctx.shadowBlur = 20 * scale;
  ctx.shadowOffsetY = 6 * scale;
  ctx.beginPath(); ctx.arc(center, center, outer, 0, Math.PI * 2);
  ctx.fillStyle = lit(ctx, center, center, outer, theme.bezel);
  ctx.fill();
  ctx.restore();
  ctx.beginPath(); ctx.arc(center, center, outer - 1.5 * scale, 0, Math.PI * 2);
  ctx.strokeStyle = theme.bezelLine;
  ctx.lineWidth = 3 * scale;
  ctx.stroke();

  ctx = layer("overlay");
  // The face sinks slightly under the bezel, and a soft sheen falls across
  // its upper half.
  const rimShade = ctx.createRadialGradient(center, center, radius - 30 * scale, center, center, radius);
  rimShade.addColorStop(0, "rgba(0, 0, 0, 0)");
  rimShade.addColorStop(1, "rgba(0, 0, 0, 0.26)");
  ctx.beginPath(); ctx.arc(center, center, radius, 0, Math.PI * 2);
  ctx.fillStyle = rimShade;
  ctx.fill();
  const sheen = ctx.createLinearGradient(0, center - radius, 0, center + radius * 0.2);
  sheen.addColorStop(0, "rgba(255, 255, 255, 0.16)");
  sheen.addColorStop(1, "rgba(255, 255, 255, 0)");
  ctx.fillStyle = sheen;
  ctx.fill();
  ctx.beginPath(); ctx.arc(center, center, radius, 0, Math.PI * 2);
  ctx.strokeStyle = "rgba(0, 0, 0, 0.28)";
  ctx.lineWidth = 2 * scale;
  ctx.stroke();
  // A small axle hole: dark inside, shaded from the top, with light
  // catching its lower lip.
  const depth = ctx.createRadialGradient(center, center - hole * 0.4, hole * 0.2, center, center, hole);
  depth.addColorStop(0, "rgba(0, 0, 0, 0.92)");
  depth.addColorStop(1, "rgba(0, 0, 0, 0.6)");
  ctx.beginPath(); ctx.arc(center, center, hole, 0, Math.PI * 2);
  ctx.fillStyle = depth;
  ctx.fill();
  ctx.beginPath(); ctx.arc(center, center, hole + 1.5 * scale, Math.PI * 0.15, Math.PI * 0.85);
  ctx.strokeStyle = "rgba(255, 255, 255, 0.35)";
  ctx.lineWidth = 3 * scale;
  ctx.lineCap = "round";
  ctx.stroke();

  // The pointer is drawn with its pivot at the sprite's origin plus padding,
  // so a frame can rotate it about the pin.
  const pad = 24 * scale, head = wheelGeometry.head * scale, length = (wheelGeometry.tip - wheelGeometry.pivot) * scale;
  ctx = layer("pointer", Math.ceil(2 * (head + pad)), Math.ceil(head + length + 2 * pad));
  const x = head + pad, y = head + pad, spread = Math.acos(head / length);
  ctx.save();
  ctx.shadowColor = "rgba(0, 0, 0, 0.38)";
  ctx.shadowBlur = 12 * scale;
  ctx.shadowOffsetY = 4 * scale;
  ctx.beginPath();
  ctx.moveTo(x, y + length);
  ctx.arc(x, y, head, Math.PI / 2 + spread, Math.PI / 2 - spread + Math.PI * 2);
  ctx.closePath();
  const body = ctx.createLinearGradient(0, y - head, 0, y + length);
  body.addColorStop(0, mixWheelColor(theme.accent, "#ffffff", 0.22));
  body.addColorStop(1, theme.accent);
  ctx.fillStyle = body;
  ctx.fill();
  ctx.restore();
  ctx.lineJoin = "round";
  ctx.lineWidth = 4 * scale;
  ctx.strokeStyle = theme.pointerRim;
  ctx.stroke();
  ctx.beginPath(); ctx.arc(x, y, 8 * scale, 0, Math.PI * 2);
  ctx.fillStyle = theme.pointerRim;
  ctx.fill();
  wheelFrameCache.pivot = [x, y];
  wheelFrameCache.key = key;
  return wheelFrameCache;
}

// pointerAngle tilts the pointer about its pin, in radians; negative is
// towards the left, where the pegs come from. resting is where a spin will
// stop, which decides the label orientation.
function drawWheel(wheel, rotation = 0, highlight = -1, pointerAngle = 0, resting = rotation) {
  const canvas = $("wheel-canvas"), ctx = canvas.getContext("2d");
  const items = wheel?.items?.length ? wheel.items : (snapshot?.playlist?.items || []).map(({ id, label }) => ({ id, label }));
  const theme = wheelTheme();
  const size = wheelCanvasSize(canvas), center = size / 2, scale = size / 1000;
  const frame = wheelFrame(theme, size);
  ctx.clearRect(0, 0, size, size);
  ctx.drawImage(frame.base, 0, 0);
  if (items.length) {
    ctx.save();
    ctx.translate(center, center);
    ctx.rotate(rotation);
    ctx.drawImage(wheelFace(items, theme, size, highlight, resting), -center, -center);
    ctx.restore();
  } else {
    ctx.beginPath(); ctx.arc(center, center, (wheelGeometry.radius - wheelGeometry.bezel) * scale, 0, Math.PI * 2);
    ctx.fillStyle = theme.empty;
    ctx.fill();
  }
  ctx.drawImage(frame.overlay, 0, 0);
  ctx.save();
  ctx.translate(center, wheelGeometry.pivot * scale);
  ctx.rotate(pointerAngle);
  ctx.drawImage(frame.pointer, -frame.pivot[0], -frame.pivot[1]);
  ctx.restore();
}

function wheelCandidate(wheel, rotation) {
  const items = wheel?.items || [];
  if (!items.length) return null;
  const arc = Math.PI * 2 / items.length;
  const normalized = ((-rotation % (Math.PI * 2)) + Math.PI * 2) % (Math.PI * 2);
  return items[Math.floor(normalized / arc) % items.length];
}

// The context is unlocked by the first gesture (on Linux it is created with
// the wheel), but it only runs while the wheel makes sound. A running context
// keeps an audio stream open to the sound server, and one left open between
// spins is the likeliest source of stray wheel sounds heard long after a spin
// with WebKitGTK on GNOME.
function ensureWheelAudio() {
  if (preferences.wheelSound === false) {
    suspendWheelAudio();
    return null;
  }
  const AudioContext = window.AudioContext || window.webkitAudioContext;
  if (!AudioContext) return null;
  if (!wheelAudioContext) {
    try { wheelAudioContext = new AudioContext(); }
    catch (_) { return null; }
  }
  if (wheelAudioContext.state === "suspended") {
    wheelAudioContext.resume().catch(() => {});
  }
  suspendWheelAudioWhenQuiet();
  return wheelAudioContext;
}

// Every sound restarts the countdown, so the context is suspended only after
// the last tone has fully decayed and the stream has rendered silence.
function suspendWheelAudioWhenQuiet() {
  clearTimeout(wheelAudioIdleTimer);
  wheelAudioIdleTimer = setTimeout(suspendWheelAudio, 2000);
}

function suspendWheelAudio() {
  clearTimeout(wheelAudioIdleTimer);
  wheelAudioIdleTimer = 0;
  if (wheelAudioContext?.state === "running") wheelAudioContext.suspend().catch(() => {});
}

function playWheelTone(frequency, gainValue = 0.09, duration = 0.035, delay = 0) {
  const audio = ensureWheelAudio();
  if (!audio) return;
  if (audio.state === "suspended") {
    audio.resume().then(() => {
      if (audio.state === "running") playWheelTone(frequency, gainValue, duration, delay);
    }).catch(() => {});
    return;
  }
  if (audio.state !== "running") return;
  try {
    const startTime = Math.max(audio.currentTime, 0) + 0.002 + delay;
    const oscillator = audio.createOscillator();
    const gain = audio.createGain();
    oscillator.type = "triangle";
    oscillator.frequency.setValueAtTime(frequency, startTime);
    oscillator.frequency.exponentialRampToValueAtTime(Math.max(90, frequency * .72), startTime + duration);
    oscillator.onended = () => { oscillator.disconnect(); gain.disconnect(); };
    gain.gain.setValueAtTime(.0001, startTime);
    gain.gain.linearRampToValueAtTime(gainValue, startTime + .004);
    gain.gain.linearRampToValueAtTime(.0001, startTime + duration);
    oscillator.connect(gain).connect(audio.destination);
    oscillator.start(startTime);
    oscillator.stop(startTime + duration + .01);
  } catch (_) {}
}

function playWheelTick(progress) {
  const audio = ensureWheelAudio();
  if (!audio || audio.state !== "running" || audio.currentTime - lastWheelSoundTime < .028) return;
  lastWheelSoundTime = audio.currentTime;
  try {
    if (!wheelSpinOutput) {
      const compressor = audio.createDynamicsCompressor();
      const output = audio.createGain();
      compressor.threshold.value = -18;
      compressor.knee.value = 12;
      compressor.ratio.value = 5;
      compressor.attack.value = .003;
      compressor.release.value = .14;
      output.gain.value = .9;
      compressor.connect(output).connect(audio.destination);
      wheelSpinOutput = compressor;
    }

    // Long, overlapping decays make the fast part feel like a real wheel
    // rattling across pegs. The shared compressor controls their combined
    // level without stopping or shortening any individual tick.
    const startTime = audio.currentTime + .002;
    const duration = .12;
    const oscillator = audio.createOscillator();
    const gain = audio.createGain();
    oscillator.type = "triangle";
    oscillator.frequency.setValueAtTime(620 - progress * 130, startTime);
    oscillator.frequency.exponentialRampToValueAtTime(230, startTime + duration);
    gain.gain.setValueAtTime(.0001, startTime);
    gain.gain.linearRampToValueAtTime(.14, startTime + .002);
    gain.gain.exponentialRampToValueAtTime(.0001, startTime + duration);
    oscillator.connect(gain).connect(wheelSpinOutput);
    oscillator.onended = () => { oscillator.disconnect(); gain.disconnect(); };
    oscillator.start(startTime);
    oscillator.stop(startTime + duration + .01);
  } catch (_) {}
}

function playWheelResult() {
  // Let the result cut through the layered spin texture while preserving the
  // original two-note voicing, timing, and pitch fall.
  playWheelTone(440, .19, .1);
  playWheelTone(587.33, .16, .16, .085);
}

function animateWheel(wheel) {
  cancelAnimationFrame(wheelAnimation);
  const target = wheelTargetRotation(wheel);
  const arc = Math.PI * 2 / Math.max(1, wheel.items?.length || 0);
  lastWheelTick = -1;
  const frame = () => {
    if (!activeWheel || activeWheel.id !== wheel.id || activeWheel.phase !== "started" || !$("wheel-dialog").open || dismissedWheelID === wheel.id) return;
    const serverNow = Date.now() - wheelServerOffsetMs;
    const raw = (serverNow - Number(wheel.startsAtUnixMs)) / Math.max(1, Number(wheel.durationMs));
    const progress = preferences.reduceMotion ? 1 : Math.max(0, Math.min(1, raw));
    const eased = 1 - Math.pow(1 - progress, 5);
    wheelRotation = target * eased;
    // The next peg pushes the pointer aside as it arrives and lets it snap
    // back once it has passed.
    const passed = (Math.abs(wheelRotation) % arc) / arc;
    const flick = preferences.reduceMotion || progress >= 1 ? 0 : Math.max(0, (passed - 0.62) / 0.38);
    drawWheel(wheel, wheelRotation, -1, -0.36 * flick, target);
    const tick = Math.floor(Math.abs(wheelRotation) / arc);
    if (!preferences.reduceMotion && !document.hidden && raw >= 0 && raw < 1 && tick !== lastWheelTick) {
      if (lastWheelTick >= 0) playWheelTick(progress);
      lastWheelTick = tick;
    }
    const candidate = wheelCandidate(wheel, wheelRotation);
    if (candidate) $("wheel-candidate").textContent = candidate.label;
    if (progress < 1) wheelAnimation = requestAnimationFrame(frame);
  };
  frame();
}

function showWheel(wheel, serverNowUnixMs = Date.now()) {
  if (!wheel) return;
  wheelServerOffsetMs = Date.now() - Number(serverNowUnixMs || Date.now());
  const dialog = $("wheel-dialog");
  $("wheel-count").textContent = `${wheel.items?.length || 0} queue item${wheel.items?.length === 1 ? "" : "s"}`;
  if (wheel.phase === "started") {
    const changed = activeWheel?.id !== wheel.id;
    if (changed) dismissedWheelID = null;
    activeWheel = wheel;
    if (dismissedWheelID !== wheel.id && !dialog.open) dialog.showModal();
    $("wheel-status").textContent = `${wheel.requesterName || "A participant"} is spinning…`;
    dialog.classList.remove("has-winner");
    $("wheel-spin-again").disabled = true;
    if (changed && dismissedWheelID !== wheel.id) {
      // The server starts the spin after a short lead-in; the suspended audio
      // resumes during it.
      ensureWheelAudio();
      animateWheel(wheel);
    }
  } else if (wheel.phase === "completed") {
    const wasSpinning = activeWheel?.id === wheel.id && activeWheel?.phase === "started";
    activeWheel = wheel;
    cancelAnimationFrame(wheelAnimation);
    if (dismissedWheelID !== wheel.id && !dialog.open) dialog.showModal();
    wheelRotation = wheelTargetRotation(wheel);
    drawWheel(wheel, wheelRotation, wheel.winner);
    $("wheel-status").textContent = "Selected for the room";
    dialog.classList.add("has-winner");
    $("wheel-candidate").textContent = wheel.items?.[wheel.winner]?.label || "Queue item selected";
    $("wheel-spin-again").disabled = !canControl();
    if (wasSpinning && dialog.open && !document.hidden && dismissedWheelID !== wheel.id) playWheelResult();
  } else if (wheel.phase === "cancelled") {
    activeWheel = null;
    dismissedWheelID = null;
    cancelAnimationFrame(wheelAnimation);
    dialog.close();
    showToast(wheel.reason || "The wheel spin was cancelled", "error");
  }
}

function openWheelWindow() {
  // After the wheel has painted: creating the audio context can take a while.
  requestAnimationFrame(() => setTimeout(ensureWheelAudio));
  const dialog = $("wheel-dialog");
  if (!dialog.open) dialog.showModal();
  dismissedWheelID = null;
  if (activeWheel?.phase === "started") animateWheel(activeWheel);
  const items = (snapshot?.playlist?.items || []).map(({ id, label }) => ({ id, label }));
  if (!activeWheel) {
    const preview = { items, winner: 0, turns: 0, visualSeed: 0 };
    wheelRotation = 0;
    drawWheel(preview, 0);
    $("wheel-status").textContent = items.length >= 2 ? "The server chooses one item for everyone" : "Add at least two queue items";
    dialog.classList.remove("has-winner");
    $("wheel-candidate").textContent = items.length ? "Ready to spin" : "Queue is empty";
    $("wheel-count").textContent = `${items.length} queue item${items.length === 1 ? "" : "s"}`;
    $("wheel-spin-again").disabled = !canControl() || items.length < 2;
  }
}

function dismissWheelWindow() {
  if (activeWheel) dismissedWheelID = activeWheel.id;
  cancelAnimationFrame(wheelAnimation);
  if ($("wheel-dialog").open) $("wheel-dialog").close();
}

// Whether this participant's own file is not the one the room follows, in
// which case the backend does not sync it. The room follows whoever last
// controlled playback, then the selected item, as the backend decides it.
function ownMediaDiffers() {
  const own = self()?.media;
  if (!own) return false;
  const people = snapshot.participants;
  const followed = people.find((person) => person.id === snapshot.playback.setBy)?.media
    || snapshot.playlist.items[snapshot.playlist.selected]?.media
    || people.find((person) => person.media)?.media;
  return Boolean(followed?.fingerprint && own.fingerprint && followed.fingerprint !== own.fingerprint);
}

// The badge reports this participant's own player: other people's positions
// are not shared, so "In sync" claims nothing about them. Someone else's
// different file shows on their own row under People.
function renderSyncBadge(media = referenceMedia()) {
  const badge = $("sync-state");
  let text = "Waiting for media", tone = "", title = "";
  if (!connected()) {
    text = "Not synced"; tone = "badge-warning";
    title = "The connection to the room is lost, so your player no longer follows it";
  } else if (media && ownMediaDiffers()) {
    text = "Different file"; tone = "badge-warning";
    title = "You have a different file loaded than the room, so your player is not synced";
  } else if (media) {
    const drift = Math.abs(Number(syncStatus.driftSeconds) || 0);
    const behind = Number(syncStatus.driftSeconds) > 0;
    switch (syncStatus.state) {
      case "synced":
        text = "In sync"; tone = "badge-success";
        title = `Your player is within ${drift < 0.05 ? "0.05" : drift.toFixed(2)} s of the room`;
        break;
      case "catching-up":
        text = "Syncing"; tone = "badge-warning";
        title = `Your player is ${drift.toFixed(1)} s ${behind ? "behind" : "ahead of"} the room and is catching up`;
        break;
      case "buffering":
        text = "Buffering"; tone = "badge-warning";
        title = "Your player is buffering";
        break;
      case "live":
        text = "Live"; tone = "badge-success";
        title = "A live broadcast: playing and pausing are shared, and everyone watches from where they joined";
        break;
      default:
        text = "Waiting for player";
        title = "Sync starts once your player has the media open";
    }
  }
  // Drift updates arrive every second or so; unchanged values are not
  // rewritten, so the badge is only restyled when it changes.
  if (badge.textContent !== text) badge.textContent = text;
  if (badge.title !== title) badge.title = title;
  const className = `badge badge-sync ${tone}`;
  if (badge.className !== className) badge.className = className;
}

function renderMediaKind(media) {
  const badge = $("media-kind");
  if (!media) {
    badge.textContent = "No media loaded";
    badge.title = "";
    return;
  }
  const parts = media.sizeBytes ? [formatBytes(media.sizeBytes)] : [];
  if (streamState.state === "active") {
    parts.push({ unavailable: "No direct path", reconnecting: "Reconnecting", cached: "Cached locally" }[streamState.route] || "Direct P2P");
    const { cachedBytes = 0, totalBytes = 0, bytesPerSecond = 0 } = streamState;
    if (totalBytes > 0) {
      const percent = Math.floor(cachedBytes / totalBytes * 100);
      parts.push(cachedBytes >= totalBytes ? "Cached" : `${percent}% cached`);
      if (bytesPerSecond >= 1024 && cachedBytes < totalBytes) parts.push(`${formatBytes(bytesPerSecond)}/s`);
    }
  } else {
    parts.push(media.fingerprint ? "Local media" : "Stream");
  }
  badge.textContent = parts.join(" · ");
  badge.title = streamState.state === "active" && streamState.totalBytes > 0
    ? `${formatBytes(streamState.cachedBytes) || "0 B"} of ${formatBytes(streamState.totalBytes)} cached on this device${streamState.error ? `\nLast transfer problem: ${streamState.error}` : ""}`
    : "";
}

function formatBytes(bytes) {
  if (!bytes) return "";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / 1024 ** index).toFixed(index > 1 ? 1 : 0)} ${units[index]}`;
}

// Rebuilding a list replaces the element under the pointer (hover flicker),
// the focused control and any open role menu, so lists are rebuilt only when
// what they display has changed.
let participantsRenderKey = "";
// A person keeps one color in People and in chat, whoever enters or leaves.
// Your own avatar takes the theme's accent.
function tintAvatar(avatar, id) {
  if (!id || id === snapshot?.selfId) return;
  let hue = 0;
  for (const char of id) hue = (hue * 31 + char.charCodeAt(0) * 137) % 360;
  avatar.style.setProperty("--avatar-ink", `light-dark(hsl(${hue} 60% 26%), hsl(${hue} 78% 79%))`);
}

function renderParticipants(referenceMedia) {
  const me = self();
  const list = $("participants");
  if (!list || !snapshot) return;
  for (const id of ["compact-count", "people-count"]) $(id).textContent = snapshot.participants.length;
  const key = JSON.stringify([
    snapshot.selfId, me?.role, connected(), bansAvailable, Boolean(referenceMedia), referenceMedia?.fingerprint,
    snapshot.participants.map(person => [person.id, person.name, person.role, person.media?.fingerprint, Boolean(person.media)])
  ]);
  if (key === participantsRenderKey && list.childElementCount === snapshot.participants.length) return;
  participantsRenderKey = key;

  list.replaceChildren(...snapshot.participants.map((person) => {
    const item = document.createElement("li");
    item.className = "participant-row";
    item.dataset.id = person.id;

    const avatar = document.createElement("span");
    avatar.className = "avatar-badge";
    tintAvatar(avatar, person.id);
    avatar.textContent = String.fromCodePoint(person.name.codePointAt(0) ?? 63).toUpperCase();

    const details = document.createElement("div");
    details.className = "participant-details";

    const name = document.createElement("span");
    name.className = "participant-name";
    name.textContent = person.id === snapshot.selfId ? `${person.name} (you)` : person.name;
    name.title = name.textContent;
    const meta = document.createElement("span");
    meta.className = "participant-status";
    meta.textContent = capitalize(person.role);
    details.append(name, meta);

    const state = document.createElement("span");
    state.className = "participant-media";
    // Matching fingerprints describe the media, not remote playback drift.
    if (!person.media) {
      state.textContent = "No media";
      if (referenceMedia) state.classList.add("missing");
    } else if (!referenceMedia?.fingerprint || !person.media.fingerprint) {
      state.textContent = "Loaded";
    } else if (person.media.fingerprint === referenceMedia.fingerprint) {
      state.textContent = "Matched";
      state.title = "The loaded media matches the room’s media";
      state.classList.add("matched");
    } else {
      state.textContent = "Different media";
      state.title = "This is a different file than the room’s, so playback here is not synced";
      state.classList.add("missing");
    }
    item.append(avatar, details, state);

    if (participantActions(person).length) {
      const more = document.createElement("button");
      more.type = "button";
      more.className = "btn btn-ghost btn-icon participant-menu-button";
      more.setAttribute("aria-haspopup", "menu");
      more.setAttribute("aria-label", `Options for ${person.name}`);
      more.title = "Role and removal";
      more.innerHTML = moreIcon;
      more.onclick = () => {
        // The list can be redrawn while the menu is open; act on the person
        // as they are now.
        const current = snapshot?.participants.find((entry) => entry.id === person.id);
        if (current) showMenuBelow(more, participantActions(current));
      };
      item.append(more);
    }
    return item;
  }));
}

// Owners can remove anyone but another owner; moderators can remove members.
function canKick(person) {
  const role = self()?.role;
  if (!person || person.id === snapshot?.selfId || person.role === "owner") return false;
  return role === "owner" || role === "moderator" && person.role === "member";
}

function canManageBans() {
  const role = self()?.role;
  return bansAvailable && (role === "owner" || role === "moderator");
}

async function kickParticipant(person) {
  const confirmed = await askConfirmation(`Remove ${person.name}?`, `${person.name} leaves the room now. They can rejoin with an invite.`, "Remove");
  if (!confirmed) return;
  await invoke("KickParticipant", person.id).catch(showError);
}

async function banParticipant(person) {
  const confirmed = await askConfirmation(`Ban ${person.name}?`, `${person.name} leaves the room now and can't join it again from their device, even with an invite, until the ban is lifted from the playback control menu.`, "Ban");
  if (!confirmed) return;
  await invoke("BanParticipant", person.id).catch(showError);
}

const moreIcon = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1" fill="currentColor" stroke="none"/><circle cx="19" cy="12" r="1" fill="currentColor" stroke="none"/></svg>';

// What this participant may do to person: change their role (owners) and
// remove or ban them.
function participantActions(person) {
  const items = [];
  if (!connected()) return items;
  if (self()?.role === "owner" && person.role !== "owner" && person.id !== snapshot?.selfId) {
    const setRole = (role) => () => { closePopovers(); invoke("SetRole", person.id, role).catch(showError); };
    items.push(
      menuHeading("Role"),
      menuButton("Member", setRole("member"), { checked: person.role === "member" }),
      menuButton("Moderator", setRole("moderator"), { checked: person.role === "moderator" })
    );
  }
  if (canKick(person)) {
    items.push(menuSeparator(), menuButton("Remove from room…", () => { closePopovers(); kickParticipant(person); }, { danger: true }));
    if (bansAvailable) items.push(menuButton("Ban from room…", () => { closePopovers(); banParticipant(person); }, { danger: true }));
  }
  return tidyMenu(items);
}

const playbackModes = [
  ["collaborative", "Everyone controls playback", '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 7.75-1.4"/></svg>'],
  ["moderated", "Moderators control playback", '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/></svg>']
];

// The playback control button shows the room's mode as an open or closed
// lock; its menu changes the mode (owners) and lists bans.
function renderRoomModeButton() {
  const button = $("room-mode");
  const [mode, label, icon] = playbackModes.find(([value]) => value === snapshot.room.mode) || playbackModes[0];
  const bans = canManageBans() ? (snapshot.room.bans || []).length : 0;
  const key = `${mode}|${bans}`;
  if (button.dataset.key === key) return;
  button.dataset.key = key;
  button.innerHTML = `${icon}<svg class="icon menu-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m7 10 5 5 5-5"/></svg>`;
  button.title = bans ? `${label} · ${bans} banned` : label;
}

function roomModeMenuItems() {
  const owner = connected() && self()?.role === "owner";
  const items = [menuHeading("Who can control playback?")];
  for (const [mode] of playbackModes) {
    const everyone = mode === "collaborative";
    const button = menuButton(everyone ? "Everyone" : "Host and moderators", () => {
      closePopovers();
      invoke("SetRoomMode", mode).catch(showError);
    }, { checked: snapshot.room.mode === mode, disabled: !owner });
    button.setAttribute("role", "menuitemradio");
    button.setAttribute("aria-checked", String(snapshot.room.mode === mode));
    const description = document.createElement("small");
    description.textContent = everyone ? "Anyone can play, seek or edit the queue." : "Others can watch and chat.";
    button.querySelector(".menu-label").append(description);
    button.classList.add("permission-choice");
    items.push(button);
  }
  const bans = connected() && canManageBans() ? snapshot.room.bans || [] : [];
  if (bans.length) {
    items.push(menuSeparator(), menuHeading(`Banned · ${bans.length}`), ...bans.map((ban) => menuButton(`Lift ban on ${ban.name}`, () => {
      closePopovers();
      invoke("LiftBan", ban.id).then(() => showToast(`${ban.name} can join again`)).catch(showError);
    })));
  }
  return items;
}

function menuHeading(text) {
  const heading = document.createElement("div");
  heading.className = "popover-heading";
  heading.textContent = text;
  return heading;
}

// Opens a menu of items under button, as its dropdown.
function showMenuBelow(button, items) {
  const rect = button.getBoundingClientRect();
  showContextMenu({ target: button, opener: button, clientX: rect.left, clientY: rect.bottom + 4 }, items);
}

function capitalize(value) { return value ? value[0].toUpperCase() + value.slice(1) : ""; }

let playlistRenderKey = "";
function renderPlaylist() {
  if (!snapshot) return;
  const allowed = canControl(), items = snapshot.playlist.items || [];
  if (!allowed) setMediaDrawer(false);
  if (!items.length) $("empty-hint").textContent = allowed
    ? "Drop a file or folder here, or choose a source." : hasControlRole() ? "You can add media once you're back in the room." : "The host or a moderator can add media.";
  $("playlist-count").textContent = items.length;
  $("playlist-empty").classList.toggle("hidden", items.length > 0);
  $("undo-playlist").disabled = !allowed || !canUndoPlaylist;
  $("shuffle-playlist").disabled = !allowed || upcomingCount() < 2;
  $("shuffle-all").disabled = !allowed || items.length < 2;
  $("save-playlist-file").disabled = items.length === 0;
  $("spin-wheel").disabled = !allowed || items.length < 2 || activeWheel?.phase === "started";
  $("previous-media").disabled = !allowed || snapshot.playlist.selected <= 0;
  $("next-media").disabled = !allowed || snapshot.playlist.selected < 0 || snapshot.playlist.selected >= items.length - 1;
  renderYtDlpNotice();

  const list = $("playlist");
  if (draggedPlaylistIndex >= 0) return;
  const selectedFingerprint = items[snapshot.playlist.selected]?.media?.fingerprint;
  const loaded = selectedFingerprint && snapshot.participants.some(person => person.media?.fingerprint === selectedFingerprint);
  const selected = snapshot.playlist.selected;
  const playbackState = !loaded ? "selected" : snapshot.playback.paused ? "paused" : "playing";
  const playbackLabel = { selected: "Selected", paused: "Paused", playing: "Playing" }[playbackState];
  const key = JSON.stringify([
    items, selected, allowed, availability, streamingAvailable, preferences.autoOffer !== false, streamState,
    snapshot.selfId, snapshot.streamOffers || [], preferences.youtubeQualities || {}, youtubeSupport.problem, substitutes,
    // Progress changes in place so a download cannot steal focus from a row.
    youtubePlaying, youtubeMaxHeight(), Object.entries(precache).map(([id, cache]) => [id, cache.state, cache.error]),
    snapshot.participants.map((person) => [person.id, person.name, person.availableMedia])
  ]);
  if (key === playlistRenderKey && list.querySelectorAll(".queue-item").length === items.length) {
    const currentState = list.querySelector('.queue-state[data-state="current"]');
    if (currentState) currentState.dataset.playback = playbackState;
    const current = list.querySelector(".queue-playback");
    if (current && current.textContent !== playbackLabel) current.textContent = playbackLabel;
    for (const row of list.querySelectorAll(".queue-item[data-caching]")) {
      const cache = precache[row.dataset.id];
      if (!cache) continue;
      const progress = Number(cache.progress) || 0;
      row.querySelector(".queue-state").style.setProperty("--progress", String(progress));
      const status = row.querySelector(".queue-status-tag");
      if (status) status.textContent = precacheLabel(cache);
    }
    return;
  }
  playlistRenderKey = key;
  // Older servers may not publish availability. Show counts only once reported.
  const reports = snapshot.participants.some(person => person.availableMedia?.length);
  const others = snapshot.participants.filter(person => person.id !== snapshot.selfId)
    .map(person => ({ name: person.name, files: new Set(person.availableMedia) }));
  const ownOffer = snapshot.streamOffers?.find(offer => offer.providerId === snapshot.selfId);
  const titles = queueTitles(items);
  list.replaceChildren(...items.map(queueRow));

  function queueRow(item, index) {
    const isCurrent = index === selected;
    const row = document.createElement("li");
    row.className = "queue-item";
    row.classList.toggle("active", isCurrent);
    row.draggable = false;
    row.dataset.index = String(index);
    row.dataset.id = item.id;

    const metaCol = document.createElement("div");
    metaCol.className = "queue-meta-col";

    const label = document.createElement("span");
    label.className = "queue-title";
    label.id = `queue-title-${index}`;
    label.textContent = titles[index];
    const length = item.media?.live ? "Live" : item.media?.durationSeconds ? formatTime(item.media.durationSeconds) : "";
    const size = !item.url && item.media?.sizeBytes > 0 ? formatBytes(item.media.sizeBytes) : "";
    label.title = [item.label, [length, size].filter(Boolean).join(" · ")].filter(Boolean).join("\n");

    const youtube = isYouTubeURL(item.url);
    const local = item.url || availability[item.id];
    const receiving = streamState.state === "active" && (snapshot.streamOffers || []).some((offer) => offer.id === streamState.offerId && offer.media?.fingerprint === item.media?.fingerprint);
    const friend = !local && !receiving && streamingAvailable ? friendCopy(item.media) : null;
    const fromFriend = Boolean(friend) && friend.state !== "full";
    let needsFile = !local && !receiving && !fromFriend;

    // The line under the title: where the item comes from, then the one fact
    // that matters most about it, coloured by tone when it needs attention.
    let source = item.url ? (youtube ? "YouTube" : "Online video") : local ? "Local file" : "";
    let detail = item.url || local ? "" : receiving ? "Watching the shared file"
      : friend?.state === "sharing" ? `Streams from ${friend.name}`
      : friend?.state === "full" ? `${friend.name}'s share is full`
      : friend?.state === "has" ? `${friend.name} has it`
      : "No copy on this device";
    let tone = needsFile ? "danger" : "";
    let detailTitle = friend ? {
      sharing: `${friend.name} is sharing this file; it streams to you when it plays.`,
      full: `${friend.name} is sharing this file with as many people as they allow. It streams to you once a place frees up, or locate your own copy.`,
      has: `${friend.name} has this file. It streams to you when it plays if they share files automatically; otherwise ask them to share it.`,
    }[friend.state] : needsFile ? "Choose your matching copy to play it" : "";
    const itemOwnOffer = item.media?.fingerprint && ownOffer?.media?.fingerprint === item.media.fingerprint ? ownOffer : null;
    const substitute = substitutes[item.id];
    let offerShare = false;
    if (itemOwnOffer) {
      detail = itemOwnOffer.viewerCount ? `Sharing · ${itemOwnOffer.viewerCount} watching` : "Sharing with the room";
      tone = "accent";
      detailTitle = "Sharing your copy with the room";
    } else if (local && !item.url && item.media?.fingerprint && reports && others.length && !substitute) {
      const missing = others.filter(person => !person.files.has(item.media.fingerprint)).map(person => person.name);
      const sharer = missing.length ? friendCopy(item.media) : null;
      // Faro shares the playing file by itself, so a file still waiting its
      // turn needs nothing from anyone. The playing one does when it is not
      // being shared, for example after sharing was stopped.
      const willStream = !isCurrent && streamingAvailable && preferences.autoOffer !== false && item.media.fingerprint.startsWith("file-v1:");
      if (!missing.length) {
        detail = "Everyone has it";
        detailTitle = "Everyone has a matching copy";
      } else if (sharer?.state === "sharing") {
        detail = `${sharer.name} is sharing it`;
        detailTitle = `Streams from ${sharer.name} to ${missing.join(", ")}`;
      } else if (willStream) {
        detail = `Will stream to ${missing.length > 2 ? `${missing.length} people` : missing.join(" and ")}`;
        detailTitle = `${missing.join(", ")} ${missing.length === 1 ? "doesn't" : "don't"} have this file. Your copy streams to them when it plays.`;
      } else {
        detail = missingCopiesLabel(missing);
        tone = "warning";
        offerShare = streamingAvailable && !ownOffer;
        detailTitle = `No matching copy reported by ${missing.join(", ")}`;
      }
    }
    if (substitute) {
      const timing = substituteTimingLabel(substitute.timing);
      source = "Your own file";
      detail = `${substitute.name}${timing ? ` · ${timing}` : ""}`;
      tone = "";
      detailTitle = "Plays in place of the queue's file, kept in sync with the room. Only you play it; it is never shared.";
    }
    const playingQuality = isCurrent ? youtubePlayingQuality(item.url) : "";
    const chosenQuality = youtube && savedYouTubeQuality(item.url) ? `${savedYouTubeQuality(item.url)}p` : "";
    if (item.url && (playingQuality || chosenQuality)) detail = playingQuality || chosenQuality;
    const cache = precache[item.id];
    const cacheLabel = precacheLabel(cache);
    const caching = cache?.state === "running" || cache?.state === "waiting";
    if (cacheLabel) {
      if (cache.state === "done") detail = detail ? `${detail} · Precached` : "Precached";
      else { detail = cacheLabel; tone = cache.state === "failed" ? "danger" : "accent"; }
      detailTitle = cache.state === "failed" ? cache.error || "" : cache.state === "waiting"
        ? "Continues when a friend shares the file, or once the file streams here"
        : cache.state === "done" ? "Saved on this device; plays without streaming" : "Saving to this device";
    }
    const youtubeBlocked = youtube && Boolean(youtubeSupport.problem);
    if (youtubeBlocked) {
      needsFile = true;
      tone = "danger";
      detail = youtubeSupport.ytDlp ? "Needs Deno or Node.js to play here" : "Needs yt-dlp to play here";
      detailTitle = youtubeSupport.problem;
    }
    row.classList.toggle("needs-file", needsFile);
    const saving = caching && !youtubeBlocked;
    if (saving) row.dataset.caching = "";
    const showPlayback = isCurrent && isPlaylistItemPlayable(item) && !needsFile;

    const subline = document.createElement("span");
    subline.className = "queue-subline";
    if (showPlayback) subline.append(textSpan("queue-playback", playbackLabel));
    if (source) subline.append(textSpan("queue-source", source));
    if (detail) {
      const status = textSpan(`queue-status-tag${tone ? ` tone-${tone}` : ""}`, detail);
      if (detailTitle) status.title = detailTitle;
      subline.append(status);
    }
    if (item.channel) subline.append(textSpan("queue-channel", item.channel, item.channel));
    metaCol.append(label, subline);

    // The status mark sits where an index would. The words under the title
    // say the same thing, so the mark itself stays out of the accessibility tree.
    const state = document.createElement("span");
    state.className = "queue-state";
    state.dataset.state = showPlayback ? "current" : saving ? "saving" : needsFile ? "blocked"
      : tone === "warning" || tone === "danger" ? "warning" : receiving || fromFriend ? "stream" : "ready";
    if (showPlayback) state.dataset.playback = playbackState;
    if (saving) state.style.setProperty("--progress", String(Number(cache.progress) || 0));
    state.title = detailTitle || [source, detail].filter(Boolean).join(" · ");
    const mark = document.createElement("span");
    mark.className = "queue-state-mark";
    mark.setAttribute("aria-hidden", "true");
    mark.innerHTML = '<svg class="queue-state-icon icon-playing" viewBox="0 0 24 24"><rect x="4" y="9" width="3.2" height="11" rx="1"/><rect x="10.4" y="4" width="3.2" height="16" rx="1"/><rect x="16.8" y="12" width="3.2" height="8" rx="1"/></svg><svg class="queue-state-icon icon-paused" viewBox="0 0 24 24"><rect x="6" y="5" width="4" height="14" rx="1"/><rect x="14" y="5" width="4" height="14" rx="1"/></svg>';
    state.append(mark);
    if (allowed) {
      const handle = document.createElement("span");
      handle.className = "queue-drag-handle";
      handle.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><circle cx="9" cy="6" r="1" fill="currentColor" stroke="none"/><circle cx="15" cy="6" r="1" fill="currentColor" stroke="none"/><circle cx="9" cy="12" r="1" fill="currentColor" stroke="none"/><circle cx="15" cy="12" r="1" fill="currentColor" stroke="none"/><circle cx="9" cy="18" r="1" fill="currentColor" stroke="none"/><circle cx="15" cy="18" r="1" fill="currentColor" stroke="none"/></svg>';
      handle.title = "Drag to reorder";
      handle.onpointerdown = (event) => beginPlaylistReorder(event, row, index, allowed);
      state.append(handle);
    }

    // At rest a row shows its length and the one action that fixes it. On
    // hover or keyboard focus the other actions take the length's place, in
    // space already reserved for them, so nothing the pointer is aiming at
    // moves; all of them are also in the menu.
    const actions = document.createElement("div");
    actions.className = "queue-row-actions";
    const hover = document.createElement("div");
    hover.className = "queue-hover-actions";
    if (itemOwnOffer) {
      actions.append(fixButton("Stop sharing", "stop", () => invoke("StopOfferingStream").then(() => showToast("File sharing stopped")),
        `Stop sharing · ${itemOwnOffer.viewerCount} viewer${itemOwnOffer.viewerCount === 1 ? "" : "s"}`));
    } else if (offerShare) {
      actions.append(fixButton("Share", "share", () => invoke("OfferPlaylistStream", item.id).then(() => showToast("Sharing started; friends without the file will connect automatically")).catch(showError),
        "Automatically stream your copy to friends who need it"));
    } else if (needsFile && !item.url && item.media) {
      actions.append(fixButton("Locate…", "file", () => locateItem(item.id), "Choose your matching copy"));
    }

    if (allowed && isPlaylistItemPlayable(item) && !isCurrent) hover.append(actionButton("Play", () => playPlaylist(index), false, "Play now"));
    if (youtube) {
      // Quality is a personal preference, so it stays available in moderated rooms.
      const qualityButton = actionButton("Quality", () => showYouTubeQualityMenu(qualityButton, item.url), false, youtubeQualityTitle(item.url, playingQuality));
      qualityButton.setAttribute("aria-haspopup", "menu");
      hover.append(qualityButton);
    }
    if (caching) hover.append(actionButton("Cancel precache", () => cancelPrecache(item.id), false, "Cancel precache"));
    if (allowed) hover.append(actionButton("×", () => removePlaylistItem(item.id), false, "Remove from queue"));
    const moreButton = actionButton("More", async () => {
      const rect = moreButton.getBoundingClientRect();
      const current = snapshot?.playlist?.items?.findIndex((entry) => entry.id === item.id) ?? -1;
      if (current < 0) return;
      showContextMenu({ opener: moreButton, clientX: rect.left, clientY: rect.bottom + 4 }, queueItemMenu(snapshot.playlist.items[current], current));
    }, false, "More actions");
    moreButton.setAttribute("aria-haspopup", "menu");
    hover.append(moreButton);

    const duration = document.createElement("span");
    duration.className = `queue-duration${item.media?.live ? " live" : ""}`;
    duration.textContent = length || "--:--";

    const end = document.createElement("div");
    end.className = "queue-row-end";
    end.append(duration, hover);
    actions.append(end);

    for (const button of actions.querySelectorAll("button")) button.setAttribute("aria-describedby", label.id);

    row.append(state, metaCol, actions);

    // Double-clicking a row does what its Play button does. Double-clicks on
    // the row's own controls stay with those controls, and the item already
    // selected resumes instead of being selected again, which would restart
    // it from the beginning for everyone.
    row.ondblclick = (event) => {
      if (event.target.closest(".queue-hover-actions, .queue-fix-action, .queue-drag-handle")) return;
      if (!canControl() || !isPlaylistItemPlayable(item)) return;
      if (snapshot.playlist.selected !== index) playPlaylist(index);
      else if (snapshot.playback.paused) invoke("SetPaused", false).catch(showError);
    };
    return row;
  }
}

function textSpan(className, text, title = "") {
  const span = document.createElement("span");
  span.className = className;
  span.textContent = text;
  if (title) span.title = title;
  return span;
}

function missingCopiesLabel(names) {
  if (names.length === 1) return `${names[0]} doesn't have it`;
  if (names.length === 2) return `${names[0]} and ${names[1]} don't have it`;
  return `${names.length} people don't have it`;
}

const fixIcons = {
  share: '<path d="M12 16V4M7 9l5-5 5 5M5 13v6h14v-6"/>',
  stop: '<rect x="6" y="6" width="12" height="12" rx="2"/>',
  file: '<path d="M3 6.5h7l2 2h9V18a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6.5Z"/>',
};

// A labelled button for the one action that fixes a row. The label hides in
// a narrow queue, so the accessible name is set explicitly.
function fixButton(label, icon, action, title) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "queue-action queue-fix-action";
  button.innerHTML = `<svg viewBox="0 0 24 24" aria-hidden="true">${fixIcons[icon]}</svg>`;
  button.append(textSpan("queue-fix-label", label));
  button.setAttribute("aria-label", label.replace("…", ""));
  button.title = title;
  button.onclick = () => withButtonLoading(button, action).catch(showError);
  return button;
}

function beginPlaylistReorder(event, sourceRow, sourceIndex, allowed) {
  if (!allowed || event.button !== 0) return;
  event.preventDefault();
  event.stopPropagation();
  draggedPlaylistIndex = sourceIndex;
  let targetIndex = sourceIndex, targetID = sourceRow.dataset.id;
  const startY = event.clientY;
  const rowHeight = sourceRow.getBoundingClientRect().height;
  sourceRow.classList.add("dragging");
  const clearPreview = () => document.querySelectorAll(".queue-item").forEach((node) => {
    node.classList.remove("drag-over");
    node.style.transform = "";
  });
  const updatePreview = (pointerY, nextTarget) => {
    document.querySelectorAll(".queue-item").forEach((node) => {
      const index = Number(node.dataset.index);
      node.style.transform = "";
      if (node === sourceRow) node.style.transform = `translateY(${pointerY - startY}px) scale(.99)`;
      else if (sourceIndex < nextTarget && index > sourceIndex && index <= nextTarget) node.style.transform = `translateY(${-rowHeight}px)`;
      else if (sourceIndex > nextTarget && index >= nextTarget && index < sourceIndex) node.style.transform = `translateY(${rowHeight}px)`;
    });
  };
  const move = (moveEvent) => {
    const target = document.elementFromPoint(moveEvent.clientX, moveEvent.clientY)?.closest?.(".queue-item");
    if (target && $("playlist").contains(target)) {
      document.querySelectorAll(".queue-item.drag-over").forEach((node) => node.classList.remove("drag-over"));
      target.classList.add("drag-over");
      targetIndex = Number(target.dataset.index);
      targetID = target.dataset.id;
    }
    updatePreview(moveEvent.clientY, targetIndex);
  };
  const finish = (finishEvent) => {
    document.removeEventListener("pointermove", move, true);
    document.removeEventListener("pointerup", finish, true);
    document.removeEventListener("pointercancel", finish, true);
    sourceRow.classList.remove("dragging");
    clearPreview();
    draggedPlaylistIndex = -1;
    // Rows are not rebuilt during a drag, so their IDs are the ones the
    // person saw; the backend moves them wherever they are now.
    if (targetIndex !== sourceIndex) movePlaylistItem(sourceRow.dataset.id, targetID);
  };
  document.addEventListener("pointermove", move, true);
  document.addEventListener("pointerup", finish, true);
  document.addEventListener("pointercancel", finish, true);
}

// Video details change rarely, but a live link (a channel's /live address)
// can point at another broadcast later, so its details expire sooner.
const youtubeInfoLifetime = 10 * 60 * 1000;
const liveYouTubeInfoLifetime = 60 * 1000;
async function youtubeInfo(source) {
  if (!isYouTubeURL(source)) return null;
  const cached = youtubeInfoCache.get(source);
  if (!cached || Date.now() > cached.expires) {
    const entry = { expires: Date.now() + youtubeInfoLifetime };
    entry.request = invoke("YouTubeInfo", source).then((info) => {
      if (info?.live) entry.expires = Date.now() + liveYouTubeInfoLifetime;
      return info;
    }, (error) => {
      if (youtubeInfoCache.get(source) === entry) youtubeInfoCache.delete(source);
      throw error;
    });
    youtubeInfoCache.set(source, entry);
    return entry.request;
  }
  return cached.request;
}

function savedYouTubeQuality(source) {
  return Number(preferences.youtubeQualities?.[source] || 0);
}

// Only the qualities chosen for a link are kept; Auto is the default.
function savedYouTubeQualities() {
  return Object.fromEntries(Object.entries(preferences.youtubeQualities || {}).filter(([source, height]) => isYouTubeURL(source) && Number(height) > 0).map(([source, height]) => [source, Number(height)]));
}

function youtubeMaxHeight() {
  const height = Number(preferences.youtubeMaxHeight) || 0;
  return height > 0 && height <= 8640 ? height : 0;
}

function youtubeQualityLabel(quality) {
  if (!quality?.height) return "";
  return `${quality.height}p${quality.fps > 30 ? quality.fps : ""}${quality.hdr ? " HDR" : ""}`;
}

// The quality the player shows for source, if it plays now.
function youtubePlayingQuality(source) {
  return source && youtubePlaying.source === source ? youtubeQualityLabel(youtubePlaying.quality) : "";
}

function applyYouTubePlaying(playing) {
  youtubePlaying = { source: playing?.source || "", quality: playing?.quality || null };
  if (snapshot) renderPlaylist();
}

function youtubeAutoLabel() {
  return youtubeMaxHeight() ? `Auto (up to ${youtubeMaxHeight()}p)` : "Auto";
}

function youtubeQualityTitle(source, playing) {
  const chosen = savedYouTubeQuality(source) ? `${savedYouTubeQuality(source)}p` : youtubeAutoLabel();
  return playing ? `YouTube quality: ${chosen} · playing ${playing}` : `YouTube quality: ${chosen}`;
}

async function prepareYouTubeSource(source) {
  if (!isYouTubeURL(source)) return null;
  const [info] = await Promise.all([youtubeInfo(source), invoke("SetYouTubeQuality", source, savedYouTubeQuality(source))]);
  return info;
}

// What a link needs to be queued: its title and channel, and its duration
// when already known. yt-dlp takes seconds to read a video's details, but
// YouTube's quick lookup answers at once, so the link is queued with that and
// the backend adds the rest when yt-dlp has it. Links without a quick title
// (private or removed videos, a channel's /live address) and devices that
// cannot play YouTube wait for yt-dlp, so its error is shown instead.
async function queueableYouTubeInfo(source) {
  if (!isYouTubeURL(source)) return null;
  const details = prepareYouTubeSource(source);
  if (youtubeSupport.problem) return details;
  details.catch(() => {});
  const quick = invoke("YouTubeQuickInfo", source).then((info) => (info?.title ? info : details), () => details);
  return Promise.race([details, quick]);
}

// Each Play click supersedes the previous one: a slow first click that
// finishes preparing after a second click must not select its item.
let playGeneration = 0;
async function playPlaylist(index) {
  const item = snapshot?.playlist?.items?.[index];
  if (!item || !canControl()) return;
  const generation = ++playGeneration;
  const epoch = roomEpoch;
  const current = () => generation === playGeneration && epoch === roomEpoch;
  try {
    // The backend needs this link's chosen quality before it opens it; its
    // details are not needed to play it, so they are not waited for.
    if (isYouTubeURL(item.url)) await invoke("SetYouTubeQuality", item.url, savedYouTubeQuality(item.url));
    if (!current()) return;
    // The ID picks the right item even if the queue moved meanwhile, and the
    // room starts only on that selection.
    await invoke("PlayPlaylistItem", index, item.id);
  } catch (error) { if (current()) showError(error); }
}

function friendsMissing(media) {
  return Boolean(media?.fingerprint && (snapshot?.participants || []).some((person) => person.id !== snapshot.selfId && !(person.availableMedia || []).includes(media.fingerprint)));
}

// friendCopy tells how a friend can provide an item's file: "sharing" (a
// share with room for one more), "full" (every share of it is full) or
// "has" (a friend has the file but is not sharing it yet), with the
// friend's name; null when no friend has it.
function friendCopy(media) {
  if (!media?.fingerprint || !snapshot) return null;
  const nameOf = (id) => snapshot.participants.find((person) => person.id === id)?.name || "A friend";
  const offers = (snapshot.streamOffers || []).filter((offer) => offer.providerId !== snapshot.selfId && offer.media?.fingerprint === media.fingerprint);
  const open = offers.find((offer) => offer.viewerCount < offer.maxViewers);
  if (open) return { state: "sharing", name: nameOf(open.providerId) };
  if (offers.length) return { state: "full", name: nameOf(offers[0].providerId) };
  const holder = snapshot.participants.find((person) => person.id !== snapshot.selfId && (person.availableMedia || []).includes(media.fingerprint));
  return holder ? { state: "has", name: holder.name || "A friend" } : null;
}

function friendHasFile(media) {
  return Boolean(media?.fingerprint && (snapshot?.participants || []).some((person) => person.id !== snapshot.selfId && (person.availableMedia || []).includes(media.fingerprint)));
}

function isPlaylistItemPlayable(item) {
  if (!item) return false;
  if (item.url || availability[item.id]) return true;
  const offered = (snapshot?.streamOffers || []).some((offer) => offer.media?.fingerprint === item.media?.fingerprint && (
    offer.id === streamState.offerId && streamState.state === "active" || offer.providerId !== snapshot.selfId && offer.viewerCount < offer.maxViewers
  ));
  // A friend who has the file shares it once it is selected, so it plays
  // even though nobody is sharing it yet.
  return offered || streamingAvailable && friendHasFile(item.media);
}

function actionButton(label, action, disabled = false, title = "") {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "queue-action";
  if (label === "×") {
    button.classList.add("queue-action-icon", "queue-action-danger");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M9 7V4h6v3M18 7l-1 13H7L6 7M10 11v5M14 11v5"/></svg>';
    button.setAttribute("aria-label", title || "Remove from queue");
  } else if (label === "Cancel precache") {
    button.classList.add("queue-action-icon");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="m9 9 6 6m0-6-6 6"/></svg>';
    button.setAttribute("aria-label", title);
  } else if (label === "Play") {
    button.classList.add("queue-action-icon");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 9 6-9 6V6Z" fill="currentColor" stroke="none"/></svg>';
    button.setAttribute("aria-label", title || "Play now");
  } else if (label === "More") {
    button.classList.add("queue-action-icon");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1" fill="currentColor" stroke="none"/><circle cx="19" cy="12" r="1" fill="currentColor" stroke="none"/></svg>';
    button.setAttribute("aria-label", title || "More actions");
  } else if (label === "Quality") {
    button.classList.add("queue-action-icon");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h10M18 7h2M4 12h2M10 12h10M4 17h7M15 17h5"/><circle cx="16" cy="7" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="13" cy="17" r="2"/></svg>';
    button.setAttribute("aria-label", title || "YouTube quality");
  } else if (label === "Locate file") {
    button.classList.add("queue-action-icon");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6.5h7l2 2h9v9.5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6.5Z"/><path d="m9 14 2 2 4-4"/></svg>';
    button.setAttribute("aria-label", title || "Locate matching local file");
  } else if (label === "Share file") {
    button.classList.add("queue-action-icon");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 16V4M7 9l5-5 5 5"/><path d="M5 13v6h14v-6"/></svg>';
    button.setAttribute("aria-label", title || "Share this playlist file");
  } else if (label === "Stop sharing") {
    button.classList.add("queue-action-icon", "queue-action-danger");
    button.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><rect x="6" y="6" width="12" height="12" rx="2"/></svg>';
    button.setAttribute("aria-label", title || "Stop sharing this file");
  } else {
    button.textContent = label;
    if (label === "Playing") button.classList.add("queue-action-current");
  }
  button.disabled = disabled;
  button.title = title;
  button.onclick = () => withButtonLoading(button, action).catch(showError);
  return button;
}

async function showYouTubeQualityMenu(button, source) {
  const rect = button.getBoundingClientRect();
  const anchor = { opener: button, clientX: rect.left, clientY: rect.bottom + 4 };
  showContextMenu(anchor, [menuButton("Loading qualities…", () => {}, { disabled: true })]);
  let info;
  try { info = await youtubeInfo(source); }
  catch (error) { closePopovers(); showError(error); return; }
  const current = savedYouTubeQuality(source);
  const playing = youtubePlayingQuality(source);
  const autoLabel = current === 0 && playing ? `${youtubeAutoLabel()} · playing ${playing}` : youtubeAutoLabel();
  const choices = [{ height: 0, label: autoLabel }, ...(info.qualities || []).map((quality) => ({
    height: quality.height,
    label: `${quality.height}p${quality.fps > 30 ? quality.fps : ""}${quality.hdr ? " HDR" : ""}`
  }))];
  showContextMenu(anchor, choices.map((choice) => menuButton(choice.label, async () => {
    try {
      closePopovers();
      savePreferences({ youtubeQualities: { ...(preferences.youtubeQualities || {}), [source]: choice.height } });
      if (selectedSourceURL() === source) {
        showToast(`Switching YouTube quality to ${choice.label}…`);
        await invoke("ChangeYouTubeQuality", source, choice.height);
        showToast("YouTube quality changed");
      } else {
        await invoke("SetYouTubeQuality", source, choice.height);
        showToast(`YouTube quality set to ${choice.label}`);
      }
      renderPlaylist();
      refreshPrecache();
    } catch (error) { showError(error); }
  }, { checked: choice.height === current })));
}

function selectedSourceURL() {
  const selected = snapshot?.playlist?.selected ?? -1;
  return selected >= 0 ? snapshot.playlist.items[selected]?.url || "" : "";
}

// refreshUndo asks whether the last queue edit made here can be undone: not
// once someone else changed the queue since.
async function refreshUndo() {
  if (!snapshot || !hasBackend) return;
  const epoch = roomEpoch;
  try {
    const value = Boolean(await invoke("CanUndoPlaylist"));
    if (epoch !== roomEpoch || value === canUndoPlaylist) return;
    canUndoPlaylist = value;
    render();
  } catch (_) {}
}

// queueEdit records the room, and the revision of its queue, that an edit is
// decided on. It is taken before the edit awaits a dialog or a lookup, so a
// result that arrives after the room was left is dropped rather than applied
// to another room, and a queue replaced on the strength of what was on
// screen is refused if a friend changed the queue in the meantime.
function queueEdit() { return { epoch: roomEpoch, revision: snapshot?.playlist?.revision ?? 0 }; }

// Replaces the whole queue, unless the room was left or its queue changed
// since edit was taken.
async function replacePlaylist(items, edit) {
  if (edit.epoch !== roomEpoch) return;
  await invoke("SetPlaylist", items, edit.revision);
  void refreshUndo();
}

// Edits by item ID are applied by the backend to the latest queue, so they
// never overwrite a concurrent edit; a shuffle passes the revision it was
// asked on, so it reorders only the queue on screen.
async function editPlaylist(method, ...args) {
  await invoke(method, ...args);
  void refreshUndo();
}

async function removePlaylistItem(itemID) {
  try { await editPlaylist("RemovePlaylistItem", itemID); } catch (error) { showError(error); }
}
// Moves an item to the place targetID holds, as dropping one row onto another.
async function movePlaylistItem(itemID, targetID) {
  if (!itemID || !targetID || itemID === targetID) return;
  try { await editPlaylist("MovePlaylistItem", itemID, targetID); } catch (error) { showError(error); }
}
// How many items come after the selected one: what "Shuffle upcoming" reorders.
function upcomingCount() { return snapshot ? snapshot.playlist.items.length - Math.max(0, snapshot.playlist.selected + 1) : 0; }
function shufflePlaylist(upcoming) {
  closePopovers();
  if (snapshot) editPlaylist("ShufflePlaylist", upcoming, snapshot.playlist.revision).catch(showError);
}
async function locateItem(id) {
  let path = "";
  try {
    path = await invoke("ChooseMediaFile");
    if (!path) return;
    await invoke("LocatePlaylistItem", id, path);
    await refreshAvailability();
    showToast("Matching file located");
  } catch (error) {
    // Another release of the same video can still be watched in sync.
    if (path && /does not match/i.test(errorText(error))) await useSubstitute(id, path);
    else showError(error);
  }
}

// A substitute plays a file that is not the queue item's own for it, such
// as another release of the same film. Without a path, one is chosen first.
// The sync dialog then opens, since another release often needs its
// timeline lined up.
async function useSubstitute(id, path = "") {
  const item = snapshot?.playlist?.items?.find((entry) => entry.id === id);
  if (!item) return;
  if (path) {
    const go = await askConfirmation("This is a different file",
      `"${basename(path)}" is not the same file as "${item.label}" in the queue. You can still play it in its place, `
      + "kept in sync with the room. If its timeline differs, such as a longer intro or another frame rate, you can line it up next. "
      + "Only you play this file: it is never shared with the room.",
      "Use this file", { danger: false });
    if (!go) return;
  }
  try {
    if (!path) path = await invoke("ChooseMediaFile");
    if (!path) return;
    await invoke("SetSubstitute", id, path);
    await refreshAvailability();
  } catch (error) { showError(error); return; }
  if (substitutes[id]) openSubstituteDialog(id);
}

async function removeSubstitute(id) {
  try {
    await invoke("RemoveSubstitute", id);
    await refreshAvailability();
  } catch (error) { showError(error); }
}

// substituteTimingLabel summarizes a substitute's timing for the queue.
function substituteTimingLabel(timing) {
  const parts = [];
  const offset = Number(timing?.offsetSeconds) || 0;
  if (Math.abs(offset) >= 0.05) parts.push(`${offset > 0 ? "+" : "−"}${Math.abs(offset).toFixed(1)} s`);
  const speed = Number(timing?.speed) || 1;
  if (Math.abs(speed - 1) > 0.0001) parts.push(`${(speed * 100).toFixed(1)}% speed`);
  return parts.join(", ");
}

let substituteDialogItem = "";
let substituteTimingTimer = 0;

function openSubstituteDialog(id) {
  const item = snapshot?.playlist?.items?.find((entry) => entry.id === id);
  const substitute = substitutes[id];
  if (!item || !substitute) return;
  substituteDialogItem = id;
  $("substitute-item").textContent = `In place of "${item.label}"`;
  $("substitute-file").value = substitute.name;
  $("substitute-offset").value = (Number(substitute.timing?.offsetSeconds) || 0).toFixed(1);
  const speed = Number(substitute.timing?.speed) || 1;
  const select = $("substitute-speed");
  // The closest preset; the dialog only ever sets presets.
  let closest = select.options[0];
  for (const option of select.options) if (Math.abs(Number(option.value) - speed) < Math.abs(Number(closest.value) - speed)) closest = option;
  select.value = closest.value;
  select._syncCustomSelect?.();
  const dialog = $("substitute-dialog");
  if (!dialog.open) dialog.showModal();
}

// The timing applies as it is edited, so its effect shows in the player.
function scheduleSubstituteTiming(delay = 250) {
  clearTimeout(substituteTimingTimer);
  substituteTimingTimer = setTimeout(applySubstituteTiming, delay);
}

async function applySubstituteTiming() {
  clearTimeout(substituteTimingTimer);
  const id = substituteDialogItem;
  if (!id || !substitutes[id]) return;
  const offset = Math.max(-21600, Math.min(21600, Number($("substitute-offset").value) || 0));
  const speed = Number($("substitute-speed").value) || 1;
  const timing = { offsetSeconds: Math.round(offset * 1000) / 1000, speed };
  const current = substitutes[id].timing || {};
  if (timing.offsetSeconds === (Number(current.offsetSeconds) || 0) && speed === (Number(current.speed) || 1)) return;
  try {
    await invoke("SetSubstituteTiming", id, timing);
    substitutes[id] = { ...substitutes[id], timing };
    playlistRenderKey = "";
    renderPlaylist();
  } catch (error) { showError(error); }
}

function bindSubstituteDialog() {
  const offset = $("substitute-offset");
  document.querySelectorAll("#substitute-dialog [data-nudge]").forEach((button) => {
    button.addEventListener("click", () => {
      const value = (Number(offset.value) || 0) + Number(button.dataset.nudge);
      offset.value = (Math.round(value * 10) / 10).toFixed(1);
      scheduleSubstituteTiming();
    });
  });
  offset.addEventListener("input", () => scheduleSubstituteTiming(600));
  offset.addEventListener("change", () => applySubstituteTiming());
  $("substitute-speed").addEventListener("change", () => applySubstituteTiming());
  $("substitute-change").addEventListener("click", async () => {
    const id = substituteDialogItem;
    try {
      const path = await invoke("ChooseMediaFile");
      if (!path) return;
      await invoke("SetSubstitute", id, path);
      await refreshAvailability();
      if (substitutes[id]) openSubstituteDialog(id);
      else $("substitute-dialog").close();
    } catch (error) { showError(error); }
  });
  $("substitute-remove").addEventListener("click", async () => {
    const id = substituteDialogItem;
    $("substitute-dialog").close();
    await removeSubstitute(id);
  });
  $("substitute-dialog").addEventListener("close", () => {
    applySubstituteTiming();
    substituteDialogItem = "";
  });
}

function playlistSourceLabel(source) {
  try {
    const parsed = new URL(source);
    return decodeURIComponent(parsed.pathname.split("/").filter(Boolean).pop() || parsed.hostname);
  } catch (_) {
    return basename(source);
  }
}

// Loads a saved queue, or another program's playlist. A queue that already
// has items keeps them unless the user chooses to replace them.
async function loadPlaylistFromFile() {
  closePopovers();
  const epoch = roomEpoch;
  try {
    const inputs = await invoke("LoadPlaylistFile");
    if (!inputs?.length || !snapshot || epoch !== roomEpoch) return;
    for (const input of inputs) {
      if (!input.label) input.label = playlistSourceLabel(input.source || input.url || "");
    }
    const count = `${inputs.length} item${inputs.length === 1 ? "" : "s"}`;
    // Replacing is decided on the queue as it is shown now.
    const edit = queueEdit();
    if (snapshot.playlist.items.length) {
      const answer = await askChoice("Load queue",
        `Add the ${count} to the end of the queue, or replace the ${snapshot.playlist.items.length} already in it?`,
        { acceptLabel: "Add to end", danger: false, alternate: { label: "Replace queue", danger: true } });
      if (answer === "accept") {
        if (await appendToPlaylist(inputs, edit) !== null) showToast(`Added ${count} to the queue`);
        return;
      }
      if (answer !== "alternate" || edit.epoch !== roomEpoch) return;
    }
    await replacePlaylist(inputs, edit);
    showToast(`Loaded ${count}`);
  } catch (error) { showError(error); }
}

// Leaving a room you host ends it for everyone, so the action says so.
function leaveLabel() { return hosted.running ? "End room" : "Leave room"; }

function renderServerStatus() {
  for (const node of document.querySelectorAll("[data-leave-label]")) if (!node.classList.contains("is-loading")) node.textContent = leaveLabel();
  $("leave-room").title = leaveLabel();
  renderConnectionInfo();
}

function renderConnectionInfo() {
  const serverStr = hosted.running
    ? `Local · ${hosted.listenAddress || ":8999"}`
    : (lastConnectionRequest?.server ? `${lastConnectionRequest.server}` : (snapshot ? "Remote Faro server" : "—"));
  const certStr = hosted.fingerprint
    ? `${String(hosted.fingerprint).slice(0, 20)}…`
    : (snapshot ? "Pinned by invite" : "—");
  const playerStr = (snapshot && lastConnectionRequest?.player) || preferences.player || "—";
  renderSettingsPlayer();
  const peopleStr = snapshot?.participants ? `${snapshot.participants.length} user${snapshot.participants.length === 1 ? "" : "s"}` : "—";
  const statusStr = capitalize(connectionState);

  const values = {
    "info-client-version": `Faro ${appVersion}`,
    "info-player": playerStr,
    "info-connection": statusStr,
    "info-server": serverStr,
    "info-certificate": certStr,
    "stats-server-val": serverStr,
    "stats-player-val": playerStr,
    "stats-people-val": peopleStr,
    "stats-cert-val": certStr,
    "stats-client-val": `Faro ${appVersion}`
  };
  for (const [id, value] of Object.entries(values)) if ($(id)) $(id).textContent = value;

  const statusPill = $("stats-status-pill");
  if (statusPill) {
    statusPill.textContent = statusStr;
    statusPill.className = `stats-status-pill ${connectionState}`;
  }
}

function setConnection(status) {
  connectionState = status?.state || "disconnected";
  const element = $("connection-state");
  if (!element) return;
  element.className = `connection-status ${connectionState}`;
  const text = connectionState === "reconnecting" ? `Reconnecting${status.attempt ? ` (${status.attempt})` : ""}` : connectionState === "connected" ? "Connected" : "Disconnected";
  element.querySelector(".status-text").textContent = text;
  $("connection-btn")?.setAttribute("aria-label", `${text}; server stats`);
  $("leave-room")?.setAttribute("aria-label", "Room exit options");
  element.title = connected() ? "" : status?.message || "";
  renderConnectionBanner(status?.message);
  renderConnectionInfo();
  // Controls, the sync badge and menus all follow the connection.
  render();
}

// The backend keeps retrying a lost connection and reports "disconnected"
// only when retrying cannot help, with a message that says why.
function renderConnectionBanner(message = "") {
  const failed = connectionState === "disconnected";
  $("connection-banner").classList.toggle("hidden", !snapshot || connected());
  $("connection-banner").classList.toggle("failed", failed);
  // Attempts are counted in the toolbar; repeating them here would have a
  // screen reader announce every one.
  const title = failed ? "Disconnected from the room." : "Connection lost. Reconnecting…";
  const detail = failed ? message || "Leave the room, then join it again." : "Playback is not synced, and room controls are off until you're back.";
  if ($("connection-banner-title").textContent !== title) $("connection-banner-title").textContent = title;
  if ($("connection-banner-detail").textContent !== detail) $("connection-banner-detail").textContent = detail;
  $("chat-form").querySelector("[type=submit]").disabled = !connected();
  $("chat-message").placeholder = connected() ? "Message the room" : "You can send messages once you're back";
}

async function enterRoom(request) {
  lastConnectionRequest = request;
  const epoch = ++roomEpoch;
  roomOpen = true;
  // The saved settings travel with the connection, so the room's first
  // automatic stream or share already follows them.
  try {
    await invoke("Connect", { ...request, preferences: {
      sponsorBlock: preferences.sponsorBlock !== false, autoOffer: preferences.autoOffer !== false,
      chatOverlay: preferences.chatOverlay !== false, streamCacheLimit: streamCacheLimit(),
      youtubeMaxHeight: youtubeMaxHeight(), youtubeQualities: savedYouTubeQualities(),
      endOfFile: preferences.endOfFile || "stop",
    } });
  } catch (error) {
    if (epoch === roomEpoch) roomOpen = false;
    throw error;
  }
  const roomSnapshot = normalizeSnapshot(await invoke("Snapshot"));
  const status = await invoke("ServerStatus");
  if (epoch !== roomEpoch) return;
  snapshot = roomSnapshot;
  hosted = status;
  setConnection({ state: "connected" });
  render();
  if (!timeline.length) renderChat();
  // Indexing can hash thousands of files. The room is already usable, so keep
  // discovery in the background and refresh availability as results arrive.
  void indexSavedDirectories();
  void refreshYouTubeSupport();
  invoke("YouTubePlaying").then(applyYouTubePlaying, () => {});
  addPendingLaunchPaths();
}

function switchConnectMode(mode) {
  const join = mode === "join";
  $("join-tab").classList.toggle("active", join);
  $("host-tab").classList.toggle("active", !join);
  $("join-tab").setAttribute("aria-selected", String(join));
  $("host-tab").setAttribute("aria-selected", String(!join));
  $("join-tab").tabIndex = join ? 0 : -1;
  $("host-tab").tabIndex = join ? -1 : 0;
  $("join-form").classList.toggle("hidden", !join);
  $("host-form").classList.toggle("hidden", join);
}

async function copyText(value, success) {
  try {
    if (wails?.Clipboard) await wails.Clipboard.SetText(value);
    else await navigator.clipboard.writeText(value);
    if (success) showToast(success);
    return true;
  } catch (error) { showError(error); return false; }
}

let inviteTimer;
function resetInviteButton() {
  clearTimeout(inviteTimer);
  $("copy-invite").classList.remove("copied");
  $("copy-invite").querySelector("span").textContent = "Copy invite";
  $("settings-copy-invite").textContent = "Copy invite";
}

async function copyInvite() {
  const epoch = roomEpoch;
  try {
    const invite = (hosted.running && hosted.shareInvite) || await invoke("ParticipantInvite");
    if (epoch !== roomEpoch || !await copyText(invite) || epoch !== roomEpoch) return;
    clearTimeout(inviteTimer);
    $("copy-invite").classList.add("copied");
    $("copy-invite").querySelector("span").textContent = "Invite copied";
    $("settings-copy-invite").textContent = "✓ Invite copied";
    inviteTimer = setTimeout(resetInviteButton, 2000);
  } catch (error) { showError(error); }
}

// New items are appended by the backend to the room's latest queue, so a
// friend's edit made while files are being inspected is not overwritten.
// It returns null, adding nothing, when the room the additions were chosen
// in (see queueEdit) was left meanwhile.
async function appendToPlaylist(additions, edit, play = false) {
  if (edit.epoch !== roomEpoch) return null;
  const count = await invoke("AppendPlaylist", additions, play);
  void refreshUndo();
  return count;
}

// Adds files and folders' media. Paths picked in a dialog pass the edit
// taken before it opened.
// Why files or links cannot be added right now, or "" when they can.
function addingBlocked() {
  if (!snapshot || canControl()) return "";
  return hasControlRole() ? "You can add media once you're back in the room" : "Only the host and moderators can add to this room's queue";
}

async function addMediaPaths(paths, { playImmediately = false, edit = queueEdit() } = {}) {
  if (!snapshot || !canControl() || !paths?.length || edit.epoch !== roomEpoch) return;
  try {
    const expanded = hasBackend ? await invoke("ExpandMediaPaths", paths) : paths;
    if (edit.epoch !== roomEpoch) return;
    if (!expanded.length) {
      showToast("No media files found there", "error");
      return;
    }
    const play = playImmediately && expanded.length === 1;
    const additions = expanded.map((source) => ({ id: "", label: basename(source), source, url: "", media: null }));
    const count = await appendToPlaylist(additions, edit, play);
    if (count === null) return;
    showToast(play ? `Opening ${basename(expanded[0])}` : `${count} item${count === 1 ? "" : "s"} added to queue`);
  } catch (error) { showError(error); }
}

// Files opened with Faro from a file manager, or dropped on the connection
// screen, wait until there is a room.
let pendingLaunchPaths = [];
async function collectLaunchPaths() {
  if (!hasBackend) return;
  try { pendingLaunchPaths.push(...((await invoke("TakeLaunchPaths")) || [])); } catch (_) { return; }
  addPendingLaunchPaths();
}

function addPendingLaunchPaths() {
  if (!pendingLaunchPaths.length) return;
  if (!snapshot) {
    const what = pendingLaunchPaths.length === 1 ? basename(pendingLaunchPaths[0]) : `${pendingLaunchPaths.length} files`;
    showToast(`${what} will be added once you join or host a room`);
    return;
  }
  const paths = pendingLaunchPaths;
  pendingLaunchPaths = [];
  if (addingBlocked()) {
    showToast(addingBlocked(), "error");
    return;
  }
  void addMediaPaths(paths);
}

// Faro was opened with a room invite, such as a clicked faro:// link. Joining
// tells that server your name and address, so it is always confirmed.
async function collectLaunchInvite() {
  if (!hasBackend) return;
  let invite = "";
  try { invite = await invoke("TakeLaunchInvite"); } catch (_) { return; }
  if (invite) await openInvite(invite);
}

async function openInvite(invite) {
  let server = "";
  try { server = new URL(invite).host; } catch (_) {}
  if (snapshot) {
    const switching = await askConfirmation("Join another room?",
      `Faro was opened with an invite to a room${server ? ` on ${server}` : ""}. ${hosted.running ? endRoomMessage() : "Leave this room to join it?"}`,
      hosted.running ? "End room and join" : "Leave and join");
    if (!switching) return;
    await leaveRoom();
  }
  switchConnectMode("join");
  $("join-invite").value = invite;
  const name = $("join-name").value.trim();
  if (!name) {
    $("join-name").focus();
    showToast("Choose a nickname, then join the room");
    return;
  }
  const join = await askConfirmation("Join this room?",
    `Faro was opened with an invite to a room${server ? ` on ${server}` : ""}. Join it as "${name}"?`,
    "Join", { danger: false });
  if (join) $("join-form").requestSubmit();
}

async function chooseFiles(button) {
  const task = async () => {
    const edit = queueEdit();
    await addMediaPaths(await invoke("ChooseMediaFiles"), { edit });
  };
  try {
    if (button) await withButtonLoading(button, task, "Adding");
    else await task();
  } catch (error) { showError(error); }
}

function positionPopover(popover, anchor) {
  if (!popover || !anchor) return;
  const rect = anchor.getBoundingClientRect();
  const width = popover.offsetWidth;
  const left = rect.left + width > innerWidth - 8 ? rect.right - width : rect.left;
  popover.style.left = `${Math.max(8, Math.min(innerWidth - width - 8, left))}px`;
  const height = popover.offsetHeight;
  const below = rect.bottom + 4;
  const top = below + height > innerHeight - 8 && rect.top - height - 4 >= 8 ? rect.top - height - 4 : below;
  popover.style.top = `${Math.max(8, Math.min(innerHeight - height - 8, top))}px`;
}

function togglePopover(popover, anchor) {
  if (!popover || !anchor) return;
  const opening = popover.classList.contains("hidden");
  closePopovers();
  if (!opening) return;
  popover.classList.remove("hidden");
  positionPopover(popover, anchor);
  focusPopover(popover, anchor);
}

// An open menu holds the focus and gives it back to what opened it. Opened
// from the keyboard it starts on its chosen or first item; opened with the
// pointer it highlights nothing until an arrow key is pressed.
let popoverOpener = null;
let usingKeyboard = false;
document.addEventListener("keydown", () => { usingKeyboard = true; }, true);
document.addEventListener("pointerdown", () => { usingKeyboard = false; }, true);
function focusPopover(popover, opener) {
  popoverOpener = opener;
  if (opener?.hasAttribute?.("aria-haspopup")) opener.setAttribute("aria-expanded", "true");
  popover.tabIndex = -1;
  const items = [...popover.querySelectorAll(".popover-btn:not(:disabled)")].filter((item) => item.offsetParent);
  const first = items.find((item) => item.getAttribute("aria-checked") === "true") || items[0];
  (usingKeyboard && first || popover).focus({ preventScroll: !usingKeyboard });
}
function closePopovers() {
  const open = [...document.querySelectorAll(".popover:not(.hidden), .popover-menu:not(.hidden)")];
  if (!open.length) return;
  const held = open.some((node) => node.contains(document.activeElement));
  open.forEach((node) => node.classList.add("hidden"));
  const opener = popoverOpener;
  popoverOpener = null;
  if (opener?.hasAttribute?.("aria-haspopup")) opener.setAttribute("aria-expanded", "false");
  if (held && opener?.isConnected) opener.focus({ preventScroll: true });
}

function menuButton(label, action, { checked, disabled = false, danger = false, hint = "" } = {}) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = `popover-btn ${danger ? "danger-item" : ""}`;
  button.disabled = disabled;
  // Passing checked, true or false, makes the item one of a set of choices.
  button.setAttribute("role", checked === undefined ? "menuitem" : "menuitemradio");
  if (checked !== undefined) button.setAttribute("aria-checked", String(Boolean(checked)));
  const mark = document.createElement("span");
  mark.className = "menu-check";
  mark.setAttribute("aria-hidden", "true");
  mark.textContent = checked ? "✓" : "";
  const text = document.createElement("span");
  text.className = "menu-label";
  text.textContent = label;
  button.append(mark, text);
  if (hint) {
    const keys = document.createElement("kbd");
    keys.className = "menu-hint";
    keys.textContent = document.body.dataset.platform === "mac" ? hint.replace(/^Ctrl\+/, "⌘") : hint;
    button.append(keys);
  }
  button.onclick = action;
  return button;
}

function menuSeparator() {
  const line = document.createElement("hr");
  line.className = "popover-sep";
  return line;
}

// Drops separators at the edges and doubled ones left by omitted items.
function tidyMenu(items) {
  const result = [];
  for (const item of items.filter(Boolean)) {
    const separator = item.classList.contains("popover-sep");
    if (separator && (!result.length || result.at(-1).classList.contains("popover-sep"))) continue;
    result.push(item);
  }
  while (result.length && result.at(-1).classList.contains("popover-sep")) result.pop();
  return result;
}

function enhanceSelect(select) {
  if (!select || select.dataset.enhanced === "true") return;
  select.dataset.enhanced = "true";
  select.classList.add("native-select-source");
  const wrapper = document.createElement("div");
  wrapper.className = `custom-select ${select.classList.contains("select-compact") ? "compact" : ""}`;
  if (select.dataset.selectClass) wrapper.classList.add(select.dataset.selectClass);
  select.parentNode.insertBefore(wrapper, select);
  wrapper.append(select);
  const trigger = document.createElement("button");
  trigger.type = "button";
  trigger.className = "custom-select-trigger";
  trigger.setAttribute("aria-haspopup", "menu");
  trigger.setAttribute("aria-expanded", "false");
  // The button stands in for the select: one Tab stop, one name, and a click
  // on the field's label lands on it.
  const label = document.querySelector(`label[for="${select.id}"]`);
  const name = select.getAttribute("aria-label") || label?.firstChild?.textContent.trim() || "";
  select.tabIndex = -1;
  select.setAttribute("aria-hidden", "true");
  select.addEventListener("focus", () => trigger.focus());
  trigger.innerHTML = '<span class="custom-select-label"></span><svg viewBox="0 0 12 12" aria-hidden="true"><path d="m3 4.5 3 3 3-3"/></svg>';
  wrapper.append(trigger);
  const menu = document.createElement("div");
  menu.className = "popover-menu custom-select-menu hidden";
  if (select.dataset.selectClass) menu.classList.add(`${select.dataset.selectClass}-menu`);
  menu.setAttribute("role", "menu");
  (select.closest("dialog") || document.body).append(menu);

  const sync = () => {
    const option = select.options[select.selectedIndex] || select.options[0];
    trigger.querySelector(".custom-select-label").textContent = option?.textContent || "Select";
    trigger.setAttribute("aria-label", [name, option?.textContent].filter(Boolean).join(": "));
    trigger.disabled = select.disabled;
    trigger.title = select.title || option?.textContent || "";
  };
  const rebuild = () => {
    const entry = (option) => menuButton(option.textContent, () => {
      select.value = option.value;
      select.dispatchEvent(new Event("change", { bubbles: true }));
      sync();
      closePopovers();
    }, { checked: option.value === select.value, disabled: option.disabled });
    // Option groups become headed sections of the menu.
    menu.replaceChildren(...[...select.children].flatMap((child) => {
      if (child.tagName !== "OPTGROUP") return child.tagName === "OPTION" ? [entry(child)] : [];
      if (!child.children.length) return [];
      const heading = document.createElement("div");
      heading.className = "popover-heading";
      heading.textContent = child.label;
      return [heading, ...[...child.children].map(entry)];
    }));
  };
  trigger.onclick = (event) => {
    event.stopPropagation();
    rebuild();
    togglePopover(menu, trigger);
  };
  trigger.onkeydown = (event) => {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    event.preventDefault();
    trigger.click();
  };
  select._syncCustomSelect = sync;
  sync();
}

function enhanceAllSelects() {
  document.querySelectorAll("select").forEach(enhanceSelect);
}

// remember offers a "Don't ask again" box; its answer is left in
// #confirm-remember for the caller to read once the question resolves.
function askConfirmation(title, message, acceptLabel = "Continue", { remember = false } = {}) {
  return askChoice(title, message, { acceptLabel, remember }).then((answer) => answer === "accept");
}

// askChoice shows the shared question dialog and resolves with "accept",
// "cancel", "alternate" for a second way to go ahead, or "" on dismissal.
// Cancel has the focus, so it must never do anything but cancel.
function askChoice(title, message, { acceptLabel = "Continue", cancelLabel = "Cancel", remember = false, rememberLabel = "Don't ask again", danger = true, alternate = null } = {}) {
  const dialog = $("confirm-dialog");
  if (dialog.open) return Promise.resolve("");
  $("confirm-alternate").textContent = alternate?.label || "";
  $("confirm-alternate").className = `btn ${!alternate ? "hidden" : alternate.danger ? "btn-danger" : "btn-primary"}`;
  $("confirm-remember").checked = false;
  $("confirm-remember-row").classList.toggle("hidden", !remember);
  $("confirm-remember-label").textContent = rememberLabel;
  $("confirm-title").textContent = title;
  $("confirm-message").textContent = message;
  $("confirm-accept").textContent = acceptLabel;
  $("confirm-accept").className = `btn ${danger ? "btn-danger" : "btn-primary"}`;
  $("confirm-cancel").textContent = cancelLabel;
  // Escape closes the dialog without a value, which would otherwise keep the
  // previous answer and count as "accept".
  dialog.returnValue = "";
  dialog.showModal();
  $("confirm-cancel").focus();
  return new Promise((resolve) => dialog.addEventListener("close", () => resolve(dialog.returnValue), { once: true }));
}

function endRoomMessage() {
  const others = (snapshot?.participants || []).filter(person => person.id !== snapshot.selfId);
  if (!others.length) return "This stops hosting the room.";
  if (others.length > 2) return `All ${others.length} other participants will be disconnected.`;
  return `${others.map(person => person.name).join(" and ")} will be disconnected.`;
}

async function confirmLeaveRoom(quitting = false) {
  if (!preferences.confirmEndRoom || (!quitting && !hosted.running)) return true;
  const answer = await askChoice(quitting ? "End the room and quit Faro?" : "End the room?",
    endRoomMessage(), { acceptLabel: quitting ? "End room and quit" : "End room",
      cancelLabel: "Stay in room", remember: true, rememberLabel: "Don’t ask again for hosted rooms" });
  if (answer !== "accept") return false;
  if ($("confirm-remember").checked) savePreferences({ confirmEndRoom: false });
  return true;
}

async function leaveRoomWithConfirmation() {
  if (await confirmLeaveRoom()) await leaveRoom();
}

async function leaveRoom() {
  if (preferences.pauseOnLeave && canControl() && snapshot && !snapshot.playback.paused) {
    try { await invoke("SetPaused", true); } catch (error) { showError(error); }
  }
  try { await invoke("LeaveRoom"); }
  catch (error) { showError(error); }
  closeRoomView();
}

// The backend has already left the room; a server this participant hosts
// keeps running.
async function leaveRoomAfterKick(message) {
  closeRoomView();
  hosted = await invoke("ServerStatus").catch(() => ({ running: false }));
  renderConnectionInfo();
  showError(message || "You were removed from the room");
}

// The player opens on its own for what the room plays; once closed, this
// opens it again where the room is, which needs no control of the room.
function renderOpenPlayer() {
  const playing = snapshot && (snapshot.playlist.selected >= 0 || snapshot.participants.some((person) => person.media));
  const missing = Boolean(hasBackend && !playerOpen && playing && connected());
  $("player-closed").classList.toggle("hidden", !missing);
  document.querySelector(".media-badges").classList.toggle("player-missing", missing);
}

async function openPlayer() {
  const button = $("open-player");
  button.disabled = true;
  button.textContent = "Opening player…";
  try { await invoke("OpenPlayer"); }
  catch (error) { showError(error); }
  finally {
    button.disabled = false;
    button.textContent = "Open player";
  }
}

function closeRoomView() {
  resetInviteButton();
  setMediaDrawer(false);
  $("playlist-source").value = "";
  updateStreamHint();
  roomEpoch++;
  roomOpen = false;
  playerOpen = false;
  playGeneration++;
  hosted = { running: false };
  snapshot = null; timeline = []; canUndoPlaylist = false;
  playlistRenderKey = ""; participantsRenderKey = ""; availabilityKey = "";
  renderChat();
  streamingAvailable = false;
  bansAvailable = false;
  streamState = { state: "idle", offerId: "", route: "" };
  streamChat = { session: 0, state: "idle", entries: [] };
  $("stream-chat-filter").classList.add("hidden");
  if (chatFilter === "stream") document.querySelector('[data-chat-filter="all"]')?.click();
  syncStatus = { state: "idle", driftSeconds: 0 };
  timelineSegments = []; timelineSegmentKey = ""; timelineSegmentsRetryKey = "";
  isScrubbing = false;
  seekCommandPending = false;
  clearTimeout(seekReleaseTimer);
  $("settings-dialog").close();
  if ($("wheel-dialog").open) $("wheel-dialog").close();
  activeWheel = null;
  dismissedWheelID = null;
  cancelAnimationFrame(wheelAnimation);
  $("room-view").classList.add("hidden");
  $("connect-view").classList.remove("hidden");
  document.body.classList.remove("room-connected");
  setConnection({ state: "disconnected" });
}

// Client-side window chrome uses Wails v3's runtime modules directly.
document.body.dataset.platform = wails?.System?.IsMac() ? "mac" : wails?.System?.IsWindows() ? "windows" : /Mac/i.test(navigator.platform) ? "mac" : /Win/i.test(navigator.platform) ? "windows" : "linux";

$("window-minimise").onclick = () => wails?.Window?.Minimise();
$("window-maximise").onclick = () => wails?.Window?.ToggleMaximise();
$("window-close").onclick = () => wails?.Window?.Close();
$("window-titlebar").ondblclick = titlebarDoubleClick;
document.querySelector(".app-command-bar")?.addEventListener("dblclick", titlebarDoubleClick);
document.querySelector(".sidebar-brand")?.addEventListener("dblclick", titlebarDoubleClick);
window.addEventListener("blur", () => document.body.classList.add("window-inactive"));
window.addEventListener("focus", () => document.body.classList.remove("window-inactive"));

// Connection forms wiring
$("join-tab").onclick = () => switchConnectMode("join");
$("host-tab").onclick = () => switchConnectMode("host");
$("join-tab").onkeydown = $("host-tab").onkeydown = (event) => {
  if (!["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End"].includes(event.key)) return;
  event.preventDefault();
  const mode = event.key === "Home" || event.key !== "End" && event.currentTarget.id === "host-tab" ? "join" : "host";
  switchConnectMode(mode);
  $(`${mode}-tab`).focus();
};
// A connection attempt can take a while (a relayed peer, an unreachable
// server), so the form offers Cancel until it finishes.
let connectAttempt = null;
async function withCancellableConnect(prefix, task) {
  const attempt = { cancelled: false };
  connectAttempt = attempt;
  const cancel = $(`${prefix}-cancel`);
  cancel.classList.remove("hidden");
  try {
    await task(attempt);
    // Cancel pressed just as the room opened: leave it again.
    if (attempt.cancelled && snapshot) await leaveRoom();
  } catch (error) {
    if (!attempt.cancelled) $(`${prefix}-error`).textContent = errorText(error);
  } finally {
    if (connectAttempt === attempt) connectAttempt = null;
    cancel.classList.add("hidden");
  }
}
for (const prefix of ["join", "host"]) {
  $(`${prefix}-cancel`).onclick = () => {
    if (!connectAttempt) return;
    connectAttempt.cancelled = true;
    $(`${prefix}-error`).textContent = "";
    invoke("CancelConnect").catch(() => {});
  };
}

$("join-form").onsubmit = async (event) => {
  event.preventDefault(); $("join-error").textContent = "";
  const button = event.submitter || $("join-form").querySelector("[type=submit]");
  await withButtonLoading(button, () => withCancellableConnect("join", async () => {
    rememberConnectPreferences("join");
    await enterRoom(connectionRequest("join", $("join-invite").value.trim()));
  }), "Connecting");
};
$("host-mode").onchange = () => {
  const advanced = $("host-mode").value === "advanced";
  document.querySelectorAll(".host-advanced").forEach((field) => field.classList.toggle("hidden", !advanced));
  $("host-public").required = advanced;
  $("host-listen").required = advanced;
  $("host-mode-hint").textContent = advanced ? "Use a reachable server address and configure your router or firewall if needed." : "No account or port forwarding. Keep Faro open while your friends are watching.";
};
$("host-mode").onchange();
$("host-form").onsubmit = async (event) => {
  event.preventDefault(); $("host-error").textContent = "";
  const button = event.submitter || $("host-form").querySelector("[type=submit]");
  await withButtonLoading(button, () => withCancellableConnect("host", async () => {
    let startedServer = false;
    try {
      rememberConnectPreferences("host");
      // Joining needs a working player; check it before starting the server.
      await invoke("PlayerExecutable", $("host-player").value, $("host-executable").value.trim());
      hosted = await invoke("StartServer", {
        mode: $("host-mode").value,
        listenAddress: $("host-listen").value.trim(),
        publicHost: $("host-public").value.trim(),
        protected: $("host-protected").checked
      });
      startedServer = true;
      await enterRoom(connectionRequest("host", hosted.localInvite));
      if (hosted.resumed) showToast("Hosting this room again with the same invite. Friends rejoin on their own.");
    } catch (error) {
      if (startedServer) {
        try { await invoke("StopServer"); } catch (_) {}
        hosted = { running: false };
      }
      throw error;
    }
  }), "Starting");
};

// Room controls wiring
if ($("connection-btn")) {
  $("connection-btn").onclick = (event) => {
    event.stopPropagation();
    renderConnectionInfo();
    togglePopover($("server-stats-menu"), $("connection-btn"));
  };
}
if ($("stats-open-session")) {
  $("stats-open-session").onclick = () => {
    closePopovers();
    document.querySelector('[data-settings="session"]').click();
    openPreferences();
  };
}
$("leave-room").onclick = (event) => { event.stopPropagation(); togglePopover($("session-menu"), $("leave-room")); };
$("disconnect").onclick = () => { closePopovers(); leaveRoomWithConfirmation().catch(showError); };
$("settings-leave").onclick = async () => {
  if (await confirmLeaveRoom()) withButtonLoading($("settings-leave"), leaveRoom, hosted.running ? "Ending" : "Leaving").catch(showError);
};
$("reconnect").onclick = async () => { if (!lastConnectionRequest) return; await withButtonLoading($("reconnect"), async () => { try { await enterRoom(lastConnectionRequest); showToast("Connection restored"); } catch (error) { showError(error); } }, "Reconnecting"); };
$("connection-banner-leave").onclick = () => { leaveRoomWithConfirmation().catch(showError); };
$("room-mode").onclick = () => { if (snapshot) showMenuBelow($("room-mode"), roomModeMenuItems()); };
$("pause").onclick = () => invoke("SetPaused", !snapshot.playback.paused).catch(showError);
const positionControl = $("position");
positionControl.onpointerdown = () => {
  isScrubbing = true;
  clearTimeout(seekReleaseTimer);
};
positionControl.oninput = (event) => {
  isScrubbing = true;
  clearTimeout(seekReleaseTimer);
  $("current-time").textContent = formatTime(Number(event.target.value));
  updateScrubberProgress(Number(event.target.value));
  describePosition(Number(event.target.value));
};
positionControl.onchange = async (event) => {
  isScrubbing = true;
  seekCommandPending = true;
  clearTimeout(seekReleaseTimer);
  const duration = playbackDuration();
  if (!duration) {
    seekCommandPending = false;
    releaseScrubber(0);
    return;
  }
  const target = clamp(event.target.value, 0, duration);
  event.target.value = String(target);
  try { await invoke("Seek", target); }
  catch (error) { showError(error); }
  finally {
    seekCommandPending = false;
    releaseScrubber();
  }
};
positionControl.onpointerup = () => { if (!seekCommandPending) releaseScrubber(); };
positionControl.onpointercancel = () => releaseScrubber(0);
positionControl.onblur = () => { if (!seekCommandPending) releaseScrubber(); };
$("back-ten").onclick = () => invoke("Seek", Math.max(0, projectedPlaybackPosition() - Number(preferences.skipSeconds || 10))).catch(showError);
$("forward-ten").onclick = () => {
  const duration = playbackDuration();
  const target = projectedPlaybackPosition() + Number(preferences.skipSeconds || 10);
  invoke("Seek", duration ? Math.min(duration, target) : target).catch(showError);
};
$("rate-decrease").onclick = () => nudgePlaybackRate(-1);
$("rate-increase").onclick = () => nudgePlaybackRate(1);
$("playback-rate").onchange = (event) => {
  const rate = Number(event.target.value);
  if (rate > 0 && rate !== Number(event.target.dataset.value)) invoke("SetRate", rate).catch(showError);
};
$("previous-media").onclick = () => playPlaylist(snapshot.playlist.selected - 1);
$("next-media").onclick = () => playPlaylist(snapshot.playlist.selected + 1);

$("copy-invite").onclick = copyInvite;
$("settings-copy-invite").onclick = () => $("copy-invite").click();

// Playlist wiring
const streamDrawer = $("stream-drawer");
function setMediaDrawer(open) {
  streamDrawer.classList.toggle("hidden", !open);
  $("add-file").setAttribute("aria-expanded", String(open));
  if (open) {
    $("playlist-source").focus();
    void refreshYouTubeSupport();
  }
}
$("add-file").onclick = () => setMediaDrawer(streamDrawer.classList.contains("hidden"));
$("empty-add-file").onclick = () => chooseFiles($("empty-add-file"));
$("empty-url").onclick = () => setMediaDrawer(true);
$("empty-playlist").onclick = loadPlaylistFromFile;
$("source-files").onclick = () => { setMediaDrawer(false); chooseFiles(); };
$("source-folder").onclick = () => { setMediaDrawer(false); $("add-folder").click(); };
$("source-playlist").onclick = () => { setMediaDrawer(false); loadPlaylistFromFile(); };
$("add-stream-btn").onclick = () => $("playlist-source").focus();
$("close-stream-drawer").onclick = () => { setMediaDrawer(false); $("add-file").focus(); };
function updateStreamHint() {
  $("stream-input-hint").classList.toggle("hidden", !isYouTubeURL($("playlist-source").value) || !youtubeSupport.problem);
}
$("playlist-source").oninput = updateStreamHint;
$("playlist-source").onkeydown = event => {
  if (event.key === "Enter" && !event.isComposing) { event.preventDefault(); $("add-playlist").click(); }
};
$("collapse-panels").onclick = () => {
  const collapsed = document.querySelector(".workspace-grid").classList.toggle("panels-collapsed");
  $("collapse-panels").setAttribute("aria-expanded", String(!collapsed));
  $("collapse-panels").title = collapsed ? "Show room panels" : "Collapse room panels";
};
for (const tab of document.querySelectorAll(".compact-panels [data-panel]")) {
  tab.onclick = () => {
    tab.closest(".inspector-card").dataset.panel = tab.dataset.panel;
    for (const other of tab.parentElement.querySelectorAll("[data-panel]")) other.setAttribute("aria-pressed", String(other === tab));
    if (tab.dataset.panel === "chat") $("chat").scrollTop = $("chat").scrollHeight;
  };
}

$("add-playlist").onclick = async () => {
  const source = $("playlist-source").value.trim();
  if (!source || addingPlaylistURL) return;
  const button = $("add-playlist");
  const input = $("playlist-source");
  addingPlaylistURL = true;
  button.disabled = true;
  button.classList.add("is-loading");
  button.querySelector("span").textContent = "Adding";
  input.disabled = true;
  const edit = queueEdit();
  try {
    const info = await queueableYouTubeInfo(source);
    const label = info?.title || playlistSourceLabel(source);
    await appendToPlaylist([{ id: "", label, source, url: "", channel: info?.channel || "", media: null, durationSeconds: Number(info?.duration) || 0 }], edit);
    input.value = "";
    updateStreamHint();
    setMediaDrawer(false);
  } catch (error) {
    showError(error);
    if (isYouTubeURL(source)) void refreshYouTubeSupport();
  }
  finally {
    addingPlaylistURL = false;
    input.disabled = false;
    button.classList.remove("is-loading");
    button.querySelector("span").textContent = "Add";
    button.disabled = !canControl();
  }
};

$("add-folder").onclick = async () => {
  closePopovers();
  const edit = queueEdit();
  try {
    const directory = await invoke("ChooseMediaDirectory");
    if (!directory) return;
    await addMediaPaths([directory], { edit });
  } catch (error) { showError(error); }
};
$("clear-playlist").onclick = async () => {
  closePopovers();
  // Clears the queue that was confirmed: if a friend added to it while the
  // question was open, the server refuses rather than dropping their item.
  const edit = queueEdit();
  if (await askConfirmation("Clear queue?", "This removes every item from the shared queue.", "Clear queue")) replacePlaylist([], edit).catch(showError);
};
$("undo-playlist").onclick = async () => {
  closePopovers();
  try { await invoke("UndoPlaylist"); }
  catch (error) { showError(error); }
  void refreshUndo();
};
$("shuffle-playlist").onclick = () => shufflePlaylist(true);
$("playlist-more").onclick = (event) => { event.stopPropagation(); togglePopover($("playlist-menu"), $("playlist-more")); };
$("save-playlist").onclick = () => { closePopovers(); copyText(snapshot.playlist.items.map((item) => item.url || item.label).join("\n"), "Playlist copied as text"); };
$("shuffle-all").onclick = () => shufflePlaylist(false);
$("load-playlist-file").onclick = () => loadPlaylistFromFile();
$("save-playlist-file").onclick = async () => { closePopovers(); try { const path = await invoke("SavePlaylistFile"); if (path) showToast("Queue saved"); } catch (error) { showError(error); } };
$("spin-wheel").onclick = () => { closePopovers(); openWheelWindow(); };
$("wheel-dialog").addEventListener("cancel", () => {
  if (activeWheel) dismissedWheelID = activeWheel.id;
  cancelAnimationFrame(wheelAnimation);
});
$("wheel-dialog").addEventListener("close", () => {
  if ($("wheel-dialog").open) return;
  if (activeWheel) dismissedWheelID = activeWheel.id;
  cancelAnimationFrame(wheelAnimation);
});
$("close-wheel").onclick = dismissWheelWindow;
$("wheel-spin-again").onclick = async () => {
  if (!snapshot || !canControl() || snapshot.playlist.items.length < 2) return;
  ensureWheelAudio();
  await withButtonLoading($("wheel-spin-again"), () => invoke("SpinPlaylistWheel"), "Spinning").catch(showError);
};
// A page may only make sound after a gesture, so the first one unlocks the
// wheel for spins somebody else starts. Not on Linux: creating the context
// loads GStreamer on the page's thread, and the first time after a boot that
// rescans its plugins, which froze the window for over a second on the first
// click. WebKitGTK also counts events sent by the backend as gestures, so
// there the context can wait until the wheel is shown.
if (document.body.dataset.platform !== "linux") {
  for (const eventName of ["pointerdown", "keydown", "click"]) {
    document.addEventListener(eventName, () => ensureWheelAudio(), { once: true, capture: true });
  }
}

// Chat and library wiring
$("chat-form").onsubmit = async (event) => {
  event.preventDefault();
  const input = $("chat-message"), message = input.value.trim();
  if (!message) return;
  const button = event.submitter || $("chat-form").querySelector("[type=submit]");
  await withButtonLoading(button, async () => { await invoke("SendChat", message); input.value = ""; }).catch(showError);
};
$("clear-chat").onclick = () => {
  if (chatFilter === "stream") streamChat.entries = [];
  else timeline = [];
  renderChat();
};
document.querySelectorAll("[data-chat-filter]").forEach((button) => {
  button.onclick = () => {
    chatFilter = button.dataset.chatFilter || "all";
    document.querySelectorAll("[data-chat-filter]").forEach((candidate) => {
      const active = candidate.dataset.chatFilter === chatFilter;
      candidate.classList.toggle("active", active);
      candidate.setAttribute("aria-pressed", String(active));
    });
    renderChat();
  };
});
$("add-media-directory").onclick = () => withButtonLoading($("add-media-directory"), async () => {
  try {
    const directory = await invoke("ChooseMediaDirectory");
    if (!directory) return;
    const dirs = [...new Set([...mediaDirectories(), directory])];
    localStorage.setItem("faro.mediaDirectories", JSON.stringify(dirs));
    renderMediaDirectories();
    const count = await invoke("IndexMediaDirectory", directory);
    await refreshAvailability();
    showToast(`Indexed ${count} media files`);
  } catch (error) { showError(error); }
}, "Indexing");

function addChat(chat) {
  appendTimeline({ kind: "chat", value: chat, sentAtUnixMs: chat.sentAtUnixMs });
}

function addActivity(activity) {
  appendTimeline({ kind: "activity", value: activity, sentAtUnixMs: activity.sentAtUnixMs });
}

// New entries are appended instead of rebuilding the feed, and the feed only
// follows new messages while the reader is already at the bottom.
function appendTimeline(entry) {
  timeline.push(entry);
  if (timeline.length > 500) timeline = timeline.slice(-500);
  const chatStream = $("chat");
  if (!chatStream || (chatFilter !== "all" && entry.kind !== chatFilter)) return;
  const following = chatStream.scrollHeight - chatStream.scrollTop - chatStream.clientHeight < 24;
  chatStream.querySelector(".chat-empty")?.remove();
  chatStream.append(entry.kind === "activity" ? renderActivity(entry) : renderChatMessage(entry));
  while (chatStream.childElementCount > 500) chatStream.firstElementChild.remove();
  groupChatRow(chatStream.firstElementChild);
  groupChatRow(chatStream.lastElementChild);
  if (following) chatStream.scrollTop = chatStream.scrollHeight;
  else if (entry.kind === "chat") $("chat-new-messages")?.classList.remove("hidden");
}

// Shown when a message arrives while the reader is scrolled up in the feed.
$("chat").addEventListener("scroll", () => {
  const chatStream = $("chat");
  if (chatStream.scrollHeight - chatStream.scrollTop - chatStream.clientHeight < 24) $("chat-new-messages")?.classList.add("hidden");
});
$("chat-new-messages")?.addEventListener("click", () => {
  const chatStream = $("chat");
  chatStream.scrollTop = chatStream.scrollHeight;
  $("chat-new-messages").classList.add("hidden");
});

function activityDescription(activity) {
  const name = activity.participantName || "Someone";
  switch (activity.action) {
    case "sponsorblock.skipped": return `SponsorBlock skipped a segment at ${formatTime(activity.positionSeconds)}`;
    case "playback.paused": return `${name} paused at ${formatTime(activity.positionSeconds)}`;
    case "playback.resumed": return `${name} resumed playback`;
    case "playback.seeked": {
      const delta = Number(activity.deltaSeconds || 0);
      if (Math.abs(delta) >= 1 && Math.abs(delta) <= 90) {
        return `${name} skipped ${delta > 0 ? "forward" : "back"} ${Math.round(Math.abs(delta))}s`;
      }
      return `${name} seeked to ${formatTime(activity.positionSeconds)}`;
    }
    case "playback.rate": return `${name} changed speed to ${rateLabel(Number(activity.rate || 1))}`;
    case "playlist.updated": return `${name} updated the queue · ${activity.itemCount} item${activity.itemCount === 1 ? "" : "s"}`;
    case "playlist.played": return `${name} played ${displayTitle(activity.itemLabel) || "a queue item"}`;
    case "wheel.started": return `${name} spun the wheel`;
    case "wheel.completed": return `The wheel chose ${displayTitle(activity.itemLabel) || "a queue item"}`;
    case "participant.kicked": return `${name} removed ${activity.targetName || "someone"} from the room`;
    case "participant.banned": return `${name} banned ${activity.targetName || "someone"} from the room`;
    default: return `${name} changed the room`;
  }
}

function activityIcon(action) {
  if (action === "sponsorblock.skipped") return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m8 7 8 5-8 5V7Z"/><path d="M18 7v10"/></svg>';
  if (action === "playback.paused") return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 7v10M15 7v10"/></svg>';
  if (action === "playback.resumed" || action === "playlist.played") return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 9 6-9 6V6Z"/></svg>';
  if (action === "playback.seeked") return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12h14M8 9l-3 3 3 3M16 9l3 3-3 3"/></svg>';
  if (action === "playback.rate") return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 17a8 8 0 1 1 16 0M12 13l4-4"/></svg>';
  if (action === "playlist.updated") return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M8 7h11M8 12h11M8 17h11"/><circle cx="4" cy="7" r="1"/><circle cx="4" cy="12" r="1"/><circle cx="4" cy="17" r="1"/></svg>';
  if (action === "wheel.started" || action === "wheel.completed") return '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="8"/><path d="M12 4v16M4 12h16M6.3 6.3l11.4 11.4M6.3 17.7 17.7 6.3"/></svg>';
  if (action === "participant.kicked" || action === "participant.banned") return '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="10" cy="8" r="3.5"/><path d="M3.5 19a6.5 6.5 0 0 1 13 0M16 9h5"/></svg>';
  return '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="3"/></svg>';
}

const timelineRows = new WeakMap();

function renderActivity(entry) {
  const activity = entry.value;
  const row = document.createElement("div");
  row.className = "activity-msg-row";
  timelineRows.set(row, entry);
  const icon = document.createElement("span");
  icon.className = "activity-msg-icon";
  icon.innerHTML = activityIcon(activity.action);
  const text = document.createElement("span");
  text.className = "activity-msg-text";
  text.textContent = activityDescription(activity);
  text.title = text.textContent;
  const time = document.createElement("time");
  time.className = "activity-msg-time";
  time.textContent = new Date(entry.sentAtUnixMs).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  row.append(icon, text, time);
  return row;
}

// Message text with its web addresses as links, which open in the browser.
// Built from nodes, never markup: the text comes from other people.
function linkedText(value) {
  const text = String(value ?? ""), nodes = [];
  let end = 0;
  for (const match of text.matchAll(/https?:\/\/[^\s<>"]+/gi)) {
    let address = match[0];
    // Punctuation after an address belongs to the sentence, and so does a
    // closing bracket the address never opened.
    for (;;) {
      const last = address.at(-1);
      const open = { ")": "(", "]": "[", "}": "{" }[last];
      if (!/[.,;:!?'…]/.test(last) && !(open && address.split(last).length > address.split(open).length)) break;
      address = address.slice(0, -1);
    }
    if (!URL.canParse?.(address)) continue;
    const link = document.createElement("a");
    link.className = "chat-link";
    link.href = address;
    link.textContent = address;
    link.draggable = false;
    link.onclick = link.onauxclick = (event) => {
      event.preventDefault();
      if (event.button !== 2) wails?.Browser?.OpenURL(address).catch(showError);
    };
    nodes.push(text.slice(end, match.index), link);
    end = match.index + address.length;
  }
  return [...nodes, text.slice(end)];
}

// Messages sent close together by one person read as a block: only the first
// shows who it is from.
function groupChatRow(row) {
  const entry = timelineRows.get(row), previous = timelineRows.get(row.previousElementSibling);
  const sender = (item) => item?.value.message === undefined ? null : item.value.participantId || item.value.participantName;
  const joined = Boolean(previous) && sender(entry) !== null && sender(entry) === sender(previous) &&
    Math.abs(entry.sentAtUnixMs - previous.sentAtUnixMs) < 5 * 60 * 1000;
  row.classList.toggle("chat-continued", joined);
  return row;
}

function renderChatMessage(entry) {
  const message = entry.value;
  const row = document.createElement("div");
  row.className = "chat-msg-row";
  timelineRows.set(row, entry);
  const avatar = document.createElement("div");
  avatar.className = "chat-msg-avatar";
  avatar.setAttribute("aria-hidden", "true");
  avatar.textContent = String.fromCodePoint((message.participantName || "?").codePointAt(0)).toUpperCase();
  tintAvatar(avatar, message.participantId || message.participantName);
  const body = document.createElement("div");
  body.className = "chat-msg-body";
  const head = document.createElement("div");
  head.className = "chat-msg-header";
  const author = document.createElement("span");
  author.className = "chat-msg-author";
  author.textContent = message.participantName;
  const time = document.createElement("time");
  time.className = "chat-msg-time";
  time.textContent = new Date(entry.sentAtUnixMs).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  const text = document.createElement("p");
  text.className = "chat-msg-text";
  text.append(...linkedText(message.message));
  head.append(author, time);
  body.append(head, text);
  row.append(avatar, body);
  return row;
}

function renderChat() {
  const chatStream = $("chat");
  if (!chatStream) return;
  // The broadcast's chat is read only; messages to the room are written in
  // the other tabs.
  $("chat-form").classList.toggle("hidden", chatFilter === "stream");
  const visible = chatFilter === "stream" ? streamChat.entries : timeline.filter((entry) => chatFilter === "all" || entry.kind === chatFilter);
  if (!visible.length) {
    const label = chatFilter === "stream" ? "Waiting for the broadcast's chat…" : chatFilter === "activity" ? "No room activity yet." : chatFilter === "chat" ? "No chat messages yet." : "Chat messages and room activity will appear here.";
    chatStream.innerHTML = '<div class="chat-empty"><span>✦</span><p></p></div>';
    chatStream.querySelector(".chat-empty p").textContent = label;
    return;
  }
  chatStream.replaceChildren(...visible.map((entry) => entry.kind === "stream" ? renderStreamChatMessage(entry) : entry.kind === "activity" ? renderActivity(entry) : renderChatMessage(entry)));
  for (const row of chatStream.children) groupChatRow(row);
  chatStream.scrollTop = chatStream.scrollHeight;
  $("chat-new-messages")?.classList.add("hidden");
}

function renderStreamChatMessage(entry) {
  const message = entry.value;
  const text = [message.amount, message.text].filter(Boolean).join(" · ");
  const row = renderChatMessage({ value: { participantName: message.author || "?", message: text }, sentAtUnixMs: entry.sentAtUnixMs });
  row.classList.add("stream-chat-row");
  row.dataset.streamMessage = message.id;
  // YouTube names are handles ("@name"); the avatar shows the name's letter.
  row.querySelector(".chat-msg-avatar").textContent = (message.author || "?").replace(/^@/, "").slice(0, 1).toUpperCase() || "?";
  return row;
}

// A broadcast's chat can be busy, so it keeps fewer messages than the room
// feed and is shown only in its own tab.
const streamChatLimit = 300;
function receiveStreamChat(update) {
  const session = Number(update.session) || 0;
  // A chat that ended stays ended: its last messages may arrive after the
  // notice that it stopped.
  if (session < streamChat.session || session === streamChat.session && streamChat.state !== "active") return;
  if (session > streamChat.session) streamChat = { session, state: "active", entries: [] };
  streamChat.state = update.state || streamChat.state;
  const removed = new Set(update.removed || []);
  if (removed.size) streamChat.entries = streamChat.entries.filter((entry) => !removed.has(entry.value.id));
  const added = (update.messages || []).map((message) => ({ kind: "stream", value: message, sentAtUnixMs: message.sentAtUnixMs || Date.now() }));
  streamChat.entries.push(...added);
  if (streamChat.entries.length > streamChatLimit) streamChat.entries = streamChat.entries.slice(-streamChatLimit);
  // The tab lasts as long as the broadcast's chat is followed: it goes with
  // the broadcast, whether the player closed or something else started.
  const available = streamChat.state === "active";
  if (!available) streamChat.entries = [];
  $("stream-chat-filter").classList.toggle("hidden", !available);
  if (chatFilter !== "stream") return;
  if (!available) {
    document.querySelector('[data-chat-filter="all"]')?.click();
    return;
  }
  const chatStream = $("chat");
  if (removed.size || !chatStream.querySelector(".stream-chat-row")) { renderChat(); return; }
  const following = chatStream.scrollHeight - chatStream.scrollTop - chatStream.clientHeight < 24;
  chatStream.append(...added.map(renderStreamChatMessage));
  while (chatStream.childElementCount > streamChatLimit) chatStream.firstElementChild.remove();
  for (const row of chatStream.children) groupChatRow(row);
  if (following) chatStream.scrollTop = chatStream.scrollHeight;
  else if (added.length) $("chat-new-messages")?.classList.remove("hidden");
}

// Menus and settings dialog
document.addEventListener("click", (event) => {
  // A click on an element that opens a menu must not close the menu it just
  // opened (the quality menu can open before its click finishes bubbling).
  if (!event.target.closest(".popover, .popover-menu, [aria-haspopup]")) {
    closePopovers();
  }
});
function openPopover() {
  return document.querySelector(".popover:not(.hidden), .popover-menu:not(.hidden), #context-menu:not(.hidden)");
}

document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    // Escape closes one layer at a time, as native menus do: an open menu
    // closes and the dialog under it stays.
    if (openPopover()) {
      event.preventDefault();
      event.stopPropagation();
      closePopovers();
    }
    return;
  }
  // Tab leaves the menu, continuing from the control that opened it.
  if (event.key === "Tab") { closePopovers(); return; }
  // Arrow keys, Home and End move through the open menu, as native menus do.
  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
  const menu = [...document.querySelectorAll(".popover-menu:not(.hidden), #context-menu:not(.hidden)")].pop();
  if (!menu) return;
  const items = [...menu.querySelectorAll(".popover-btn")].filter((item) => !item.disabled && item.offsetParent !== null);
  if (!items.length) return;
  event.preventDefault();
  const position = items.indexOf(document.activeElement);
  const next = event.key === "Home" ? 0 : event.key === "End" ? items.length - 1
    : event.key === "ArrowDown" ? (position + 1) % items.length : (position <= 0 ? items.length - 1 : position - 1);
  items[next].focus();
}, true);
function openPreferences() {
  if (!$("settings-dialog").open) hydrateSettingsPlayer();
  // The session page is about the current room.
  const session = document.querySelector('[data-settings="session"]');
  session.classList.toggle("hidden", !snapshot);
  if (!snapshot && session.classList.contains("active")) document.querySelector('[data-settings="general"]').click();
  renderShortcuts();
  renderConnectionInfo();
  void refreshTrayStatus();
  void refreshQuitConfirmation();
  if (!$("settings-dialog").open) $("settings-dialog").showModal();
}
$("open-settings").onclick = openPreferences;
$("welcome-settings").onclick = openPreferences;
$("settings-dialog").addEventListener("click", (event) => { if (event.target === $("settings-dialog")) $("settings-dialog").close(); });
const settingsSearch = $("settings-search");
const settingsResults = $("settings-results");
const settingsTabs = [...document.querySelectorAll("[data-settings]")];
const settingsPages = [...document.querySelectorAll("[data-page]")];
const shortcutModifier = document.body.dataset.platform === "mac" ? "⌘" : "Ctrl + ";
settingsSearch.placeholder = `Search settings    ${shortcutModifier}K`;

function renderShortcuts() {
  const commands = [
    ["Play or pause", "Space"],
    [`Skip back or forward ${preferences.skipSeconds} seconds`, "← / →"],
    ["Decrease or increase speed", "< / >"],
    ["Choose media files", shortcutModifier + "O"],
    ["Open preferences", shortcutModifier + ","],
    ["Search preferences", shortcutModifier + "K"],
    ["Navigate a menu", "↑ / ↓ / Home / End"],
    ["Close a menu or dialog", "Esc"]
  ];
  $("shortcut-list").replaceChildren(...commands.map(([label, keys]) => {
    const row = document.createElement("div");
    const name = document.createElement("dt");
    name.textContent = label;
    const value = document.createElement("dd");
    const key = document.createElement("kbd");
    key.textContent = keys;
    value.append(key);
    row.append(name, value);
    return row;
  }));
}

function showSettingsPage(tab) {
  settingsSearch.value = "";
  settingsResults.classList.add("hidden");
  settingsResults.replaceChildren();
  for (const button of settingsTabs) {
    button.classList.toggle("active", button === tab);
    if (button === tab) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
  for (const page of settingsPages) page.classList.toggle("hidden", page.dataset.page !== tab.dataset.settings);
  settingsResults.parentElement.scrollTop = 0;
  if (tab.dataset.settings === "legal") loadLegalInfo();
  if (tab.dataset.settings === "youtube") void showYouTubePreferences();
}
for (const tab of settingsTabs) tab.onclick = () => showSettingsPage(tab);

settingsSearch.oninput = () => {
  const words = settingsSearch.value.trim().toLowerCase().split(/\s+/);
  if (!words[0]) {
    settingsResults.classList.add("hidden");
    settingsResults.replaceChildren();
    const active = settingsTabs.find(tab => tab.classList.contains("active"));
    settingsPages.find(page => page.dataset.page === active.dataset.settings).classList.remove("hidden");
    return;
  }
  settingsResults.replaceChildren();
  settingsResults.classList.remove("hidden");
  settingsResults.parentElement.scrollTop = 0;
  for (const page of settingsPages) {
    page.classList.add("hidden");
    const tab = settingsTabs.find(button => button.dataset.settings === page.dataset.page);
    if (tab.classList.contains("hidden")) continue;
    const category = tab.textContent.trim();
    const seen = new Set();
    for (const node of page.querySelectorAll("h3, .form-label, .checkbox-content strong, dt, [data-theme-option], .btn, .session-info-list span")) {
      if (node.closest(".hidden:not([data-page])")) continue;
      const title = node.textContent.trim();
      const text = [category, title, node.closest(".checkbox-row")?.textContent].join(" ").toLowerCase();
      if (!title || seen.has(title) || !words.every(word => text.includes(word))) continue;
      seen.add(title);
      const result = document.createElement("button");
      result.type = "button";
      result.className = "pref-nav-btn";
      result.textContent = `${category}  ›  ${title}`;
      result.onclick = () => {
        showSettingsPage(tab);
        const target = node.closest(".form-group, .checkbox-row") || node;
        if (!target.isConnected) return;
        target.scrollIntoView({ block: "center" });
        if (!target.matches("button")) target.tabIndex = -1;
        target.focus({ preventScroll: true });
      };
      settingsResults.append(result);
    }
  }
  if (!settingsResults.childElementCount) settingsResults.textContent = "No matching settings";
};
settingsSearch.onkeydown = event => {
  if (event.key === "Enter") {
    event.preventDefault();
    settingsResults.querySelector("button")?.click();
  } else if (event.key === "Escape" && settingsSearch.value) {
    event.stopPropagation();
    event.preventDefault();
    settingsSearch.value = "";
    settingsSearch.oninput();
  }
};
$("settings-dialog").addEventListener("close", () => {
  if (settingsSearch.value) {
    settingsSearch.value = "";
    settingsSearch.oninput();
  }
});

// YouTube sign-in. yt-dlp uses the YouTube cookies of a browser the user is
// signed in with, or of an exported cookies.txt file. The backend validates
// and saves the choice; Faro itself never asks for a password. Browsers found
// on this device, Flatpak and Snap installs and Firefox forks included, are
// offered by name; any other browser yt-dlp knows can be chosen with a
// profile typed in.
const youtubeSignInURL = `https://accounts.google.com/ServiceLogin?service=youtube&continue=${encodeURIComponent("https://www.youtube.com/")}`;
const youtubeBrowserNames = {
  firefox: "Firefox", chrome: "Google Chrome", chromium: "Chromium", brave: "Brave", edge: "Microsoft Edge",
  opera: "Opera", vivaldi: "Vivaldi", safari: "Safari"
};
let youtubeAccount = { browser: "", profile: "", cookiesFile: "" };
let youtubeAccountLoad = null;
let youtubeAccountCheck = 0;
// What the last check found: state is "unchecked", "checking", "signedIn"
// or "signedOut", for the account in key.
let youtubeAccountState = { key: "", state: "unchecked", name: "", handle: "", message: "" };
let youtubeBrowsers = [];
let youtubeBrowsersLoad = null;
$("youtube-windows-note").classList.toggle("hidden", document.body.dataset.platform !== "windows");

function youtubeAccountKey(account = youtubeAccount) {
  return JSON.stringify([account.browser || "", account.profile || "", account.cookiesFile || ""]);
}

function youtubeAccountEnabled(account = youtubeAccount) { return Boolean(account.browser || account.cookiesFile); }

function detectedBrowserIndex(account = youtubeAccount) {
  if (!account.browser) return -1;
  return youtubeBrowsers.findIndex((browser) => browser.browser === account.browser && (browser.profile || "") === (account.profile || ""));
}

function youtubeAccountChoice(account = youtubeAccount) {
  if (account.cookiesFile) return "file";
  if (!account.browser) return "";
  const detected = detectedBrowserIndex(account);
  return detected >= 0 ? `detected:${detected}` : `other:${account.browser}`;
}

// The name of the browser or file the sign-in comes from.
function youtubeAccountSource(account = youtubeAccount) {
  if (account.cookiesFile) return "a cookies.txt file";
  const detected = detectedBrowserIndex(account);
  if (detected >= 0) return youtubeBrowsers[detected].name;
  const name = youtubeBrowserNames[account.browser] || account.browser;
  return account.profile ? `${name} (${account.profile.split(/[\\/]/).filter(Boolean).at(-1) || account.profile})` : name;
}

function youtubeAccountStatus(message, state = "") {
  const status = $("youtube-account-status");
  status.className = `field-status${state ? ` ${state}` : ""}`;
  status.textContent = message;
}

function renderYouTubeAccountSources(choice) {
  const select = $("youtube-account-source");
  const option = (value, label) => {
    const node = document.createElement("option");
    node.value = value;
    node.textContent = label;
    return node;
  };
  const group = (label, options) => {
    const node = document.createElement("optgroup");
    node.label = label;
    node.append(...options);
    return node;
  };
  const others = Object.entries(youtubeBrowserNames)
    .filter(([browser]) => browser !== "safari" || document.body.dataset.platform === "mac")
    .map(([browser, name]) => option(`other:${browser}`, youtubeBrowsers.length ? `${name} (choose a profile)` : name));
  select.replaceChildren(
    option("", "No account (signed out)"),
    ...(youtubeBrowsers.length ? [group("Found on this device", youtubeBrowsers.map((browser, index) => option(`detected:${index}`, browser.name)))] : []),
    group(youtubeBrowsers.length ? "Other browsers" : "Browsers", others),
    option("file", "A cookies.txt file"),
  );
  select.value = choice;
  if (select.value !== choice) select.value = "";
  select._syncCustomSelect?.();
}

function renderYouTubeAccount(choice = youtubeAccountChoice()) {
  renderYouTubeAccountSources(choice);
  $("youtube-profile-group").classList.toggle("hidden", !choice.startsWith("other:"));
  $("youtube-file-group").classList.toggle("hidden", choice !== "file");
  if (document.activeElement !== $("youtube-account-profile")) $("youtube-account-profile").value = choice.startsWith("other:") ? youtubeAccount.profile || "" : "";
  $("youtube-cookies-file").value = youtubeAccount.cookiesFile || "";
  $("youtube-cookies-file").title = youtubeAccount.cookiesFile || "";
  renderYouTubeAccountState();
}

// The account line of the YouTube page: who is signed in, at a glance.
function renderYouTubeAccountState() {
  const dot = $("youtube-account-dot"), title = $("youtube-account-title"), detail = $("youtube-account-detail");
  const button = $("youtube-account-check");
  const current = youtubeAccountState.key === youtubeAccountKey() ? youtubeAccountState : { state: "unchecked" };
  const source = youtubeAccountSource();
  button.disabled = !youtubeAccountEnabled() || current.state === "checking";
  if (!youtubeAccountEnabled()) {
    dot.className = "update-status-dot";
    title.textContent = "Not signed in";
    detail.textContent = "YouTube links play without an account. Choose a browser below if YouTube asks to confirm you're not a bot.";
    return;
  }
  switch (current.state) {
    case "checking":
      dot.className = "update-status-dot busy";
      title.textContent = "Checking the sign-in…";
      detail.textContent = `Reading the YouTube sign-in from ${source}`;
      break;
    case "signedIn":
      dot.className = "update-status-dot ok";
      title.textContent = current.name ? `Signed in as ${current.name}` : "Signed in to YouTube";
      detail.textContent = [current.handle, `from ${source}`].filter(Boolean).join(" · ");
      break;
    case "signedOut":
      dot.className = "update-status-dot error";
      title.textContent = "Not signed in";
      detail.textContent = current.message || `No YouTube sign-in found in ${source}`;
      break;
    default:
      dot.className = "update-status-dot";
      title.textContent = `Sign-in from ${source}`;
      detail.textContent = "Not checked yet";
  }
}

function loadYouTubeBrowsers() {
  if (!hasBackend) return Promise.resolve();
  youtubeBrowsersLoad ||= invoke("YouTubeBrowsers").then((browsers) => {
    youtubeBrowsers = Array.isArray(browsers) ? browsers : [];
  }, () => { youtubeBrowsers = []; });
  return youtubeBrowsersLoad;
}

function loadYouTubeAccount() {
  if (!hasBackend) return Promise.resolve();
  youtubeAccountLoad ||= Promise.all([invoke("YouTubeAccount"), loadYouTubeBrowsers()]).then(([account]) => {
    youtubeAccount = { browser: "", profile: "", cookiesFile: "", ...(account || {}) };
    renderYouTubeAccount();
  }, (error) => { youtubeAccountLoad = null; youtubeAccountStatus(errorText(error), "missing"); });
  return youtubeAccountLoad;
}

// Opening the YouTube page shows who is signed in, checking once per
// account while Faro runs.
async function showYouTubePreferences() {
  // Browsers may have been installed or signed in to since last time.
  youtubeBrowsersLoad = null;
  youtubeAccountLoad = null;
  await loadYouTubeAccount();
  void refreshYouTubeSupport();
  if (youtubeAccountEnabled() && youtubeAccountState.key !== youtubeAccountKey()) void checkYouTubeAccount();
}

// Saves the account and checks it; a refused choice shows why and the saved
// one is shown again.
async function saveYouTubeAccount(account) {
  try {
    youtubeAccount = { browser: "", profile: "", cookiesFile: "", ...(await invoke("SetYouTubeAccount", account)) };
  } catch (error) {
    renderYouTubeAccount();
    youtubeAccountStatus(errorText(error), "missing");
    return;
  }
  // Details read without the sign-in may differ from those read with it.
  youtubeInfoCache.clear();
  youtubeAccountStatus("");
  renderYouTubeAccount();
  if (youtubeAccountEnabled()) await checkYouTubeAccount();
}

async function checkYouTubeAccount() {
  const sequence = ++youtubeAccountCheck;
  const key = youtubeAccountKey();
  youtubeAccountState = { key, state: "checking", name: "", handle: "", message: "" };
  renderYouTubeAccountState();
  let result;
  try {
    const status = await invoke("CheckYouTubeAccount");
    result = { key, state: status?.signedIn ? "signedIn" : "signedOut", name: status?.name || "", handle: status?.handle || "", message: status?.message || "" };
  } catch (error) {
    result = { key, state: "signedOut", name: "", handle: "", message: errorText(error) };
  }
  if (sequence !== youtubeAccountCheck) return;
  youtubeAccountState = result;
  renderYouTubeAccountState();
}

async function chooseYouTubeCookiesFile() {
  let path = "";
  try { path = await invoke("ChooseCookiesFile"); }
  catch (error) { youtubeAccountStatus(errorText(error), "missing"); }
  if (path) await saveYouTubeAccount({ cookiesFile: path });
  else renderYouTubeAccount();
}

$("youtube-account-source").onchange = async (event) => {
  await loadYouTubeAccount();
  const choice = event.target.value;
  if (choice === "file") {
    renderYouTubeAccount("file");
    if (!youtubeAccount.cookiesFile) await chooseYouTubeCookiesFile();
    return;
  }
  if (choice.startsWith("detected:")) {
    const browser = youtubeBrowsers[Number(choice.slice("detected:".length))];
    if (browser) await saveYouTubeAccount({ browser: browser.browser, profile: browser.profile || "" });
    return;
  }
  if (choice.startsWith("other:")) {
    const browser = choice.slice("other:".length);
    // A profile typed for this browser is kept; a found one is not.
    const keep = browser === youtubeAccount.browser && detectedBrowserIndex() < 0;
    $("youtube-account-profile").value = keep ? youtubeAccount.profile || "" : "";
    await saveYouTubeAccount({ browser, profile: keep ? youtubeAccount.profile || "" : "" });
    return;
  }
  await saveYouTubeAccount({});
};
$("youtube-account-profile").onchange = (event) => {
  if (youtubeAccount.browser) void saveYouTubeAccount({ browser: youtubeAccount.browser, profile: event.target.value.trim() });
};
$("youtube-cookies-browse").onclick = () => { void chooseYouTubeCookiesFile(); };
$("youtube-account-check").onclick = () => { void checkYouTubeAccount(); };
$("youtube-sign-in").onclick = () => {
  if (!wails?.Browser) return;
  wails.Browser.OpenURL(youtubeSignInURL)
    .then(() => youtubeAccountStatus("Sign in to YouTube in your browser, choose that browser above, then check the sign-in."))
    .catch(showError);
};

// yt-dlp's version. YouTube changes often and an outdated yt-dlp is the usual
// reason links stop playing or play at a lower quality, so a newer release is
// pointed out: on the YouTube page, and above the queue while it holds a
// YouTube link. GitHub is asked only while update checks are on.
const ytDlpInstallURL = "https://github.com/yt-dlp/yt-dlp/wiki/Installation";

function refreshYtDlpVersion() {
  if (!hasBackend) return Promise.resolve();
  ytDlpVersionLoad ||= invoke("YtDlpVersion", preferences.checkUpdates !== false).then((version) => {
    ytDlpVersion = version || null;
    ytDlpVersionError = "";
  }, (error) => {
    ytDlpVersion = null;
    ytDlpVersionError = errorText(error);
  }).finally(() => {
    ytDlpVersionLoad = null;
    renderYtDlpVersion();
    renderYtDlpNotice();
  });
  return ytDlpVersionLoad;
}

function openYtDlpRelease() {
  wails?.Browser?.OpenURL(ytDlpVersion?.releaseUrl || ytDlpInstallURL).catch(showError);
}

function renderYtDlpVersion() {
  const dot = $("ytdlp-version-dot"), title = $("ytdlp-version-title"), detail = $("ytdlp-version-detail");
  const action = $("ytdlp-version-action"), command = $("ytdlp-update-command");
  const version = ytDlpVersion;
  command.classList.add("hidden");
  action.classList.add("hidden");
  if (!version?.installed) {
    dot.className = "update-status-dot error";
    title.textContent = "yt-dlp is not installed";
    detail.textContent = ytDlpVersionError || "YouTube links need yt-dlp.";
    action.textContent = "How to install";
    action.onclick = () => wails?.Browser?.OpenURL(ytDlpInstallURL).catch(showError);
    action.classList.remove("hidden");
    return;
  }
  const runtime = youtubeSupport.runtime ? ` · runs with ${youtubeSupport.runtime}` : "";
  if (version.updateAvailable) {
    dot.className = "update-status-dot available";
    title.textContent = `yt-dlp ${version.latest} is available`;
    detail.textContent = `You have ${version.installed}. Update it if YouTube links stop playing or look worse than they should.`;
    action.textContent = "Release notes";
    action.onclick = openYtDlpRelease;
    action.classList.remove("hidden");
    if (version.updateCommand) {
      command.textContent = version.updateCommand;
      command.classList.remove("hidden");
    }
    return;
  }
  dot.className = youtubeSupport.problem ? "update-status-dot error" : "update-status-dot ok";
  title.textContent = `yt-dlp ${version.installed}`;
  if (youtubeSupport.problem) detail.textContent = `${errorText(youtubeSupport.problem)}.`;
  else if (version.latest) detail.textContent = `Up to date${runtime}`;
  else detail.textContent = preferences.checkUpdates !== false ? `Installed${runtime}` : `Installed${runtime} · update checks are off`;
}

// The queue mentions a yt-dlp update only while it holds a YouTube link, and
// only until it is hidden for that release.
function renderYtDlpNotice() {
  const notice = $("ytdlp-update-notice");
  if (!notice) return;
  const version = ytDlpVersion;
  const queued = (snapshot?.playlist?.items || []).some((item) => isYouTubeURL(item.url));
  const show = Boolean(version?.updateAvailable && queued && preferences.ytDlpNoticeDismissed !== version.latest);
  notice.classList.toggle("hidden", !show);
  if (!show) return;
  $("ytdlp-update-notice-text").textContent = `yt-dlp ${version.latest} is out (you have ${version.installed}). YouTube links play best with the newest one.`;
}
$("ytdlp-update-notice-open").onclick = () => {
  openPreferences();
  document.querySelector('[data-settings="youtube"]')?.click();
};
$("ytdlp-update-notice-dismiss").onclick = () => {
  savePreferences({ ytDlpNoticeDismissed: ytDlpVersion?.latest || "" });
  renderYtDlpNotice();
};

async function loadLegalInfo() {
  if (legalInfoLoaded) return;
  try {
    const info = await invoke("LegalInfo");
    $("legal-version").textContent = info.version || "";
    $("legal-project-license").textContent = info.projectLicense || "License text unavailable.";
    $("legal-third-party").textContent = info.thirdPartyNotices || "Third-party notices unavailable.";
    legalSourceURL = info.sourceUrl || "";
    legalInfoLoaded = true;
  } catch (error) {
    $("legal-project-license").textContent = error?.message || String(error);
    $("legal-third-party").textContent = "Unable to load third-party notices.";
  }
}

$("legal-source").onclick = async () => {
  await loadLegalInfo();
  if (legalSourceURL) wails?.Browser?.OpenURL(legalSourceURL).catch(showError);
};


// Software updates. The backend owns the whole process (checking, the
// download, verification and the install); the page renders the status it
// reports through faro:update events and asks it to act.
function updateBusy(status = updateStatus) {
  return ["downloading", "installing", "restarting"].includes(status?.phase);
}

function updateVersionLabel(version) {
  return version ? `v${String(version).replace(/^v/i, "")}` : "";
}

function updatePercent(status) {
  if (!status?.downloadSize) return 0;
  return Math.max(0, Math.min(100, Math.floor((status.received / status.downloadSize) * 100)));
}

// Short progress text shared by the notices, the room button and the tray.
function updateProgressText(status) {
  switch (status.phase) {
    case "downloading": return status.downloadSize ? `Downloading · ${updatePercent(status)}%` : "Downloading…";
    case "installing": return "Installing…";
    case "restarting": return "Restarting…";
  }
  return "";
}

function applyUpdateStatus(status) {
  if (!status) return;
  const previous = updateStatus;
  updateStatus = status;
  renderUpdateNotices();
  renderUpdatePreferences();
  if ($("update-dialog").open) {
    if (!status.available && !updateBusy(status)) $("update-dialog").close();
    else renderUpdateDialog();
  }
  // Mention a newly found release once, without interrupting.
  if (status.available && status.phase === "idle" && status.latestVersion !== updateNotifiedVersion && previous && !previous.available
    && !$("update-dialog").open && !$("settings-dialog").open) {
    updateNotifiedVersion = status.latestVersion;
    showToast(`Faro ${updateVersionLabel(status.latestVersion)} is available`);
  }
}

function renderUpdateNotices() {
  const status = updateStatus;
  const visible = Boolean(status?.available);
  const busy = updateBusy(status);
  const failed = Boolean(status?.installError) && !busy;
  const version = updateVersionLabel(status?.latestVersion);
  document.querySelectorAll("[data-update-notice]").forEach((notice) => {
    notice.classList.toggle("hidden", !visible);
    if (!visible) return;
    notice.classList.toggle("busy", busy);
    notice.classList.toggle("failed", failed);
    notice.querySelector("[data-update-title]").textContent = busy ? "Updating Faro" : failed ? "Update didn't finish" : "Update available";
    notice.querySelector("[data-update-detail]").textContent = busy ? updateProgressText(status) : failed ? "Open to try again" : `Faro ${version} is ready`;
    notice.querySelector("[data-update-meter]").style.width = status.phase === "downloading" ? `${updatePercent(status)}%` : status.phase === "idle" ? "0%" : "100%";
    notice.setAttribute("aria-label", busy ? `Updating Faro: ${updateProgressText(status)}` : `Faro ${version} is available. Show the update.`);
  });
  $("updates-dot").classList.toggle("hidden", !visible);
  const pill = $("update-pill");
  pill.classList.toggle("hidden", !visible);
  pill.classList.toggle("busy", busy);
  pill.classList.toggle("failed", failed);
  $("update-pill-label").textContent = status?.phase === "downloading" && status.downloadSize ? `${updatePercent(status)}%` : busy ? "Updating…" : "Update";
  pill.title = visible ? (busy ? updateProgressText(status) : `Faro ${version} is available`) : "";
}

function relativeTime(milliseconds) {
  const seconds = Math.max(0, Math.round((Date.now() - milliseconds) / 1000));
  if (seconds < 60) return "just now";
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.round(minutes / 60);
  if (hours < 24) return `${hours} hour${hours === 1 ? "" : "s"} ago`;
  const days = Math.round(hours / 24);
  return `${days} day${days === 1 ? "" : "s"} ago`;
}

function renderUpdatePreferences() {
  const status = updateStatus;
  if (!status) return;
  const current = updateVersionLabel(status.currentVersion);
  let text = `Faro ${current}`;
  let tone = "";
  if (status.phase === "checking") {
    text = "Checking for updates…";
    tone = "busy";
  } else if (status.available) {
    text = updateBusy(status) ? `Updating to ${updateVersionLabel(status.latestVersion)} · ${updateProgressText(status)}` : `Faro ${updateVersionLabel(status.latestVersion)} is available`;
    // A known release must not hide that the latest check failed.
    if (status.checkError && !updateBusy(status)) text += " · the last check for newer releases failed";
    tone = "available";
  } else if (status.checkError) {
    text = `Couldn't check for updates. ${status.checkError}`;
    tone = "error";
  } else if (status.checkedAt) {
    text = `Faro ${current} is up to date · checked ${relativeTime(status.checkedAt)}`;
    tone = "ok";
  }
  $("update-status-text").textContent = text;
  $("update-status-dot").className = `update-status-dot ${tone}`;
  $("update-check-now").disabled = status.phase !== "idle";
  $("update-check-now").textContent = status.available && !updateBusy(status) && !status.checkError ? "View update" : "Check now";
}

// Release notes are Markdown written by GitHub's release note generator or by
// hand. A small subset is rendered as text nodes: headings, bullets and
// paragraphs, with links reduced to their text and pull request credits to
// their number. Nothing is ever inserted as HTML.
function releaseNoteText(line) {
  return line
    .replace(/\s+by @[\w-]+ in (https:\/\/github\.com\/\S+\/pull\/(\d+))/g, " (#$2)")
    .replace(/https:\/\/github\.com\/\S+\/pull\/(\d+)/g, "#$1")
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/(\*\*|__|`)/g, "")
    .replace(/^\s*\*\s+/, "")
    .trim();
}

function renderReleaseNotes(container, markdown) {
  container.replaceChildren();
  let list = null;
  for (const raw of String(markdown || "").split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || /^\*\*Full Changelog\*\*/i.test(line) || /^<!--/.test(line)) { list = null; continue; }
    const heading = line.match(/^#{1,6}\s+(.*)$/);
    const bullet = line.match(/^[-*+]\s+(.*)$/);
    if (heading) {
      list = null;
      const text = releaseNoteText(heading[1]);
      if (!text || /^what'?s changed$/i.test(text)) continue;
      const element = document.createElement("h4");
      element.textContent = text;
      container.append(element);
    } else if (bullet) {
      const text = releaseNoteText(bullet[1]);
      if (!text) continue;
      if (!list) { list = document.createElement("ul"); container.append(list); }
      const item = document.createElement("li");
      item.textContent = text;
      list.append(item);
    } else {
      list = null;
      const text = releaseNoteText(line);
      if (!text) continue;
      const element = document.createElement("p");
      element.textContent = text;
      container.append(element);
    }
  }
  return container.childElementCount > 0;
}

function roomLeaveWarning() {
  if (!snapshot) return "";
  return hosted.running
    ? "You're hosting this room. Restarting ends it for everyone watching."
    : "Restarting takes you out of this room. You can rejoin with the same invite afterwards.";
}

function renderUpdateDialog() {
  const status = updateStatus;
  if (!status) return;
  const version = updateVersionLabel(status.latestVersion);
  const busy = updateBusy(status);
  $("update-title").textContent = busy
    ? (status.phase === "downloading" ? `Downloading Faro ${version}` : status.phase === "installing" ? `Installing Faro ${version}` : "Restarting Faro")
    : `Faro ${version} is available`;
  const details = [`You have ${updateVersionLabel(status.currentVersion)}`];
  if (status.publishedAt) details.push(`released ${new Date(status.publishedAt).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })}`);
  if (status.downloadSize && status.canInstall) details.push(formatBytes(status.downloadSize));
  $("update-subtitle").textContent = details.join(" · ");

  const notesKey = `${status.latestVersion}\n${status.releaseNotes || ""}`;
  if ($("update-notes").dataset.key !== notesKey) {
    $("update-notes").dataset.key = notesKey;
    $("update-notes-section").classList.toggle("hidden", !renderReleaseNotes($("update-notes"), status.releaseNotes));
  }

  $("update-progress").classList.toggle("hidden", !busy);
  $("update-progress").classList.toggle("indeterminate", busy && (status.phase !== "downloading" || !status.downloadSize));
  if (busy) {
    const labels = { downloading: "Downloading update", installing: "Installing update", restarting: "Restarting Faro" };
    $("update-progress-label").textContent = labels[status.phase];
    $("update-progress-value").textContent = status.phase === "downloading" && status.downloadSize
      ? `${formatBytes(status.received) || "0 B"} of ${formatBytes(status.downloadSize)}`
      : "";
    $("update-progress-bar").style.width = status.phase === "downloading" && status.downloadSize ? `${updatePercent(status)}%` : "";
  }

  const note = status.phase === "installing" && status.method === "windows-installer"
    ? "Faro will close while the installer runs, then open again."
    : status.note || "";
  $("update-note").textContent = note;
  $("update-note").classList.toggle("hidden", !note || Boolean(status.installError && !busy));
  const warning = status.canInstall && status.phase !== "restarting" ? roomLeaveWarning() : "";
  $("update-warning").textContent = warning;
  $("update-warning").classList.toggle("hidden", !warning);
  const failed = Boolean(status.installError) && !busy;
  $("update-error").textContent = status.installError || "";
  $("update-error").classList.toggle("hidden", !failed);

  const install = $("update-install");
  install.disabled = busy;
  install.textContent = !status.canInstall ? "Download"
    : busy ? (status.phase === "downloading" ? "Downloading…" : status.phase === "installing" ? "Installing…" : "Restarting…")
    : failed ? "Try again"
    : snapshot && hosted.running ? "End room and update" : "Update and restart";
  install.classList.toggle("btn-danger-solid", Boolean(!busy && status.canInstall && snapshot && hosted.running));
  // Installing cannot be interrupted; the dialog can still be closed.
  $("update-later").textContent = status.phase === "downloading" ? "Cancel" : "Later";
  $("update-later").classList.toggle("hidden", status.phase === "installing" || status.phase === "restarting");
  $("update-open-download").classList.toggle("hidden", !(failed && status.downloaded));
}

function openUpdateDialog() {
  if (!updateStatus?.available) return;
  closePopovers();
  renderUpdateDialog();
  const dialog = $("update-dialog");
  if (!dialog.open) dialog.showModal();
  (updateBusy() ? $("update-later") : $("update-install")).focus();
}

function openUpdateRelease() {
  const url = updateStatus?.releaseUrl;
  if (url) wails?.Browser?.OpenURL(url).catch(showError);
}

async function checkForUpdatesNow() {
  if (updateStatus?.available && !updateBusy() && !updateStatus.checkError) { openUpdateDialog(); return; }
  try {
    const status = await invoke("CheckForUpdates");
    applyUpdateStatus(status);
    if (status.available) openUpdateDialog();
  } catch (error) {
    // The status line already explains a failed check; the toast is for a
    // build without an updater at all.
    if (!updateStatus?.checkError) showError(error);
  }
}

async function startUpdates() {
  if (!hasBackend) return;
  try { applyUpdateStatus(await invoke("UpdateStatus")); } catch { return; }
  wails.Events.On("faro:update", (event) => applyUpdateStatus(event.data));
  wails.Events.On("faro:open-update", () => openUpdateDialog());
  invoke("SetUpdateChecks", preferences.checkUpdates !== false).catch(() => {});
  if (updateStatus?.updatedFrom) {
    showToast(`Faro updated to ${updateVersionLabel(updateStatus.currentVersion)}`);
  }
  // Keep "checked 5 min ago" honest while Preferences is open.
  setInterval(() => { if ($("settings-dialog").open) renderUpdatePreferences(); }, 30000);
}

document.querySelectorAll("[data-update-notice], [data-update-open]").forEach((button) => {
  button.onclick = () => openUpdateDialog();
});
$("update-install").onclick = () => {
  if (!updateStatus?.canInstall) { openUpdateRelease(); return; }
  // The backend pauses the room itself right before restarting, when this
  // participant is still in one and allowed to.
  invoke("InstallUpdate", Boolean(preferences.pauseOnLeave)).catch(showError);
};
$("update-later").onclick = () => {
  if (updateStatus?.phase === "downloading") invoke("CancelUpdate").catch(showError);
  else $("update-dialog").close();
};
$("update-close").onclick = () => $("update-dialog").close();
$("update-release").onclick = openUpdateRelease;
$("update-open-download").onclick = () => invoke("OpenUpdateDownload").catch(showError);
$("update-dialog").addEventListener("click", (event) => { if (event.target === $("update-dialog")) $("update-dialog").close(); });
$("update-check-now").onclick = () => { void checkForUpdatesNow(); };
$("check-updates").onchange = (event) => {
  savePreferences({ checkUpdates: event.target.checked });
  invoke("SetUpdateChecks", event.target.checked).catch(() => {});
  void refreshYtDlpVersion();
};

function cycleTheme() {
  // data-theme is already resolved, so the toggle never needs the system query.
  const order = ["dark", "midnight", "pine", "light", "sage"];
  const next = order[(order.indexOf(document.documentElement.dataset.theme) + 1) % order.length];
  savePreferences({ theme: next });
}
$("welcome-theme").onclick = cycleTheme;
for (const option of document.querySelectorAll("[data-theme-option]")) {
  option.onclick = () => savePreferences({ theme: option.dataset.themeOption });
}
$("confirm-end-room").onchange = event => savePreferences({ confirmEndRoom: event.target.checked });
$("text-scale").onchange = event => savePreferences({ textScale: Number(event.target.value) });
$("compact-mode").onchange = (event) => savePreferences({ compact: event.target.checked });
$("reduce-motion").onchange = (event) => savePreferences({ reduceMotion: event.target.checked });
$("skip-seconds").onchange = (event) => savePreferences({ skipSeconds: Math.max(1, Math.min(120, Number(event.target.value) || 10)) });
function stepSkipInterval(delta) {
  const value = clamp(Number($("skip-seconds").value || preferences.skipSeconds) + delta, 1, 120);
  $("skip-seconds").value = String(value);
  savePreferences({ skipSeconds: value });
}
$("skip-decrease").onclick = () => stepSkipInterval(-1);
$("skip-increase").onclick = () => stepSkipInterval(1);
$("pause-on-leave").onchange = (event) => savePreferences({ pauseOnLeave: event.target.checked });
$("end-of-file").onchange = (event) => {
  savePreferences({ endOfFile: event.target.value });
  if (snapshot) invoke("SetEndOfFile", event.target.value).catch(showError);
};
$("sponsorblock-enabled").onchange = (event) => {
  savePreferences({ sponsorBlock: event.target.checked });
  if (snapshot) invoke("SetSponsorBlockEnabled", event.target.checked).catch(showError);
};
$("youtube-max-quality").onchange = (event) => {
  savePreferences({ youtubeMaxHeight: Number(event.target.value) || 0 });
  invoke("SetYouTubeMaxQuality", youtubeMaxHeight()).catch(showError);
  if (snapshot) renderPlaylist();
};
$("wheel-sound-enabled").onchange = (event) => savePreferences({ wheelSound: event.target.checked });
$("stream-cache-limit").onchange = (event) => {
  savePreferences({ streamCacheLimit: Number(event.target.value) || 0 });
  invoke("SetStreamCacheLimit", streamCacheLimit()).catch(showError);
};
$("chat-overlay-enabled").onchange = (event) => {
  savePreferences({ chatOverlay: event.target.checked });
  invoke("SetChatOverlayEnabled", event.target.checked).catch(showError);
};
$("auto-offer-enabled").onchange = (event) => {
  savePreferences({ autoOffer: event.target.checked });
  renderPlaylist();
  if (snapshot) invoke("SetAutoOfferEnabled", event.target.checked).catch(showError);
};
const systemThemeQuery = matchMedia("(prefers-color-scheme: dark)");
const systemThemeChanged = () => {
  if (preferences.theme === "system") applyPreferences();
};
// The media query reports real system theme changes. Re-applying the theme on
// every focus or visibility change restyled the whole page exactly when the
// compositor was redrawing the window, which showed up as flashing.
if (systemThemeQuery.addEventListener) systemThemeQuery.addEventListener("change", systemThemeChanged);
else systemThemeQuery.addListener?.(systemThemeChanged);

// These paths are fixed UI icons. Queue titles stay in textContent.
const queueIcons = {
  play: "M6 4l13 8-13 8Z",
  save: "M12 3v12m-5-5 5 5 5-5M4 16v4h16v-4",
  stop: "M5 5h14v14H5Z",
  file: "M3 6h7l2 2h9v12H3Z",
  share: "M12 16V4m-5 5 5-5 5 5M4 16v4h16v-4",
  up: "M12 20V4m-7 7 7-7 7 7",
  down: "M12 4v16m-7-7 7 7 7-7",
  copy: "M9 9h11v11H9ZM5 15H4V4h11v1",
  link: "M10 14l4-4M7 11l-2 2a4 4 0 0 0 6 6l2-2m4-4 2-2a4 4 0 0 0-6-6l-2 2",
  remove: "M4 7h16M9 7V4h6v3M18 7l-1 13H7L6 7M10 11v5M14 11v5"
};

function queueMenuButton(icon, ...args) {
  const button = menuButton(...args);
  button.classList.add("queue-option");
  button.querySelector(".menu-check").innerHTML = `<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="${queueIcons[icon]}"/></svg>`;
  return button;
}

// The menu for one queue row, shared by right-click and the row's More button.
function queueItemMenu(item, index) {
  const selectedHere = index === snapshot.playlist.selected;
  // The queue can change while the menu is open, so actions find their item
  // by ID when chosen instead of trusting the row index captured now.
  const at = (task) => () => {
    closePopovers();
    const current = snapshot?.playlist?.items?.findIndex((entry) => entry.id === item.id) ?? -1;
    if (current < 0) { showToast("That queue item was removed", "error"); return; }
    task(current);
  };
  const controls = [selectedHere
    ? queueMenuButton("play", "Resume", () => { closePopovers(); invoke("SetPaused", false).catch(showError); }, { disabled: !canControl() || !snapshot.playback.paused || !isPlaylistItemPlayable(item) })
    : queueMenuButton("play", "Play now", at((current) => playPlaylist(current)), { disabled: !canControl() || !isPlaylistItemPlayable(item) })];
  const cache = precache[item.id];
  if (cache?.state === "running" || cache?.state === "waiting") controls.push(queueMenuButton("stop", "Cancel precache", () => { closePopovers(); cancelPrecache(item.id).catch(showError); }));
  else if (cache?.state === "done") controls.push(queueMenuButton("remove", "Remove precached copy", () => { closePopovers(); invoke("RemovePrecache", item.id).then(() => showToast("Precached copy removed")).catch(showError).finally(refreshAvailability); }));
  else if (canPrecache(item)) controls.push(queueMenuButton("save", "Precache on this device", () => { closePopovers(); startPrecache(item); }));
  if (!item.url && item.media && !availability[item.id]) controls.push(queueMenuButton("file", "Locate matching file…", () => { closePopovers(); locateItem(item.id); }));
  if (!item.url && item.media && substitutes[item.id]) controls.push(
    queueMenuButton("file", "Sync your file…", () => { closePopovers(); openSubstituteDialog(item.id); }),
    queueMenuButton("stop", `Stop using "${substitutes[item.id].name}"`, () => { closePopovers(); removeSubstitute(item.id); }));
  else if (!item.url && item.media && !availability[item.id]) controls.push(queueMenuButton("file", "Play from a different file…", () => { closePopovers(); useSubstitute(item.id); }));
  const ownOffer = (snapshot.streamOffers || []).find((offer) => offer.providerId === snapshot.selfId);
  if (ownOffer && item.media && ownOffer.media?.fingerprint === item.media.fingerprint) controls.push(queueMenuButton("stop", "Stop sharing file", () => { closePopovers(); invoke("StopOfferingStream").then(() => showToast("File sharing stopped")).catch(showError); }));
  else if (!ownOffer && !item.url && availability[item.id] && streamingAvailable && friendsMissing(item.media)) controls.push(queueMenuButton("share", "Share file", () => { closePopovers(); invoke("OfferPlaylistStream", item.id).then(() => showToast("File sharing started")).catch(showError); }));
  controls.push(
    menuSeparator(),
    queueMenuButton("up", "Move up", at((current) => current > 0 && movePlaylistItem(item.id, snapshot.playlist.items[current - 1].id)), { disabled: !canControl() || index === 0 }),
    queueMenuButton("down", "Move down", at((current) => current < snapshot.playlist.items.length - 1 && movePlaylistItem(item.id, snapshot.playlist.items[current + 1].id)), { disabled: !canControl() || index === snapshot.playlist.items.length - 1 }),
    menuSeparator(),
    queueMenuButton("copy", "Copy title", () => { closePopovers(); copyText(item.label, "Title copied"); }),
    menuSeparator(),
    queueMenuButton("remove", "Remove from queue", at(() => removePlaylistItem(item.id)), { disabled: !canControl(), danger: true })
  );
  if (item.url) controls.splice(controls.length - 2, 0, queueMenuButton("link", "Copy video URL", () => { closePopovers(); copyText(item.url, "URL copied"); }));
  return controls;
}

function showContextMenu(event, items) {
  const menu = $("context-menu");
  const container = event.target?.closest?.("dialog[open]") || document.body;
  if (menu.parentElement !== container) container.append(menu);
  closePopovers();
  const opener = event.opener || document.activeElement;
  menu.replaceChildren(...items);
  menu.classList.remove("hidden");
  const width = menu.offsetWidth;
  const height = menu.offsetHeight;
  menu.style.left = `${Math.max(8, Math.min(innerWidth - width - 8, event.clientX))}px`;
  menu.style.top = `${Math.max(8, Math.min(innerHeight - height - 8, event.clientY))}px`;
  focusPopover(menu, opener);
}

async function pasteIntoControl(control, start, end, originalValue) {
  try {
    const text = wails?.Clipboard ? await wails.Clipboard.Text() : await navigator.clipboard.readText();
    if (control.readOnly || control.disabled) return;
    if (control.value !== originalValue) {
      start = control.selectionStart ?? control.value.length;
      end = control.selectionEnd ?? start;
    }
    control.setRangeText(text, start, end, "end");
    control.dispatchEvent(new Event("input", { bubbles: true }));
  } catch (error) { showError(error); }
}

document.addEventListener("contextmenu", (event) => {
  const control = event.target.closest("input, textarea");
  const editableText = control instanceof HTMLTextAreaElement || control instanceof HTMLInputElement && ["text", "search", "tel", "url", "password"].includes(control.type);
  if (editableText) {
    event.preventDefault();
    const start = control.selectionStart ?? control.value.length;
    const end = control.selectionEnd ?? start;
    const selected = end > start;
    const writable = !control.readOnly && !control.disabled;
    const originalValue = control.value;
    showContextMenu(event, [
      menuButton("Cut", async () => { closePopovers(); if (await copyText(originalValue.slice(start, end), "Copied") && control.value === originalValue) { control.setRangeText("", start, end, "start"); control.dispatchEvent(new Event("input", { bubbles: true })); } }, { disabled: !selected || !writable }),
      menuButton("Copy", () => { closePopovers(); copyText(originalValue.slice(start, end), "Copied"); }, { disabled: !selected }),
      menuButton("Paste", () => { closePopovers(); pasteIntoControl(control, start, end, originalValue); }, { disabled: !writable }),
      menuButton("Select all", () => { control.focus(); control.select(); closePopovers(); })
    ]);
    return;
  }

  const queueRow = event.target.closest(".queue-item");
  if (queueRow && snapshot) {
    event.preventDefault();
    const index = Number(queueRow.dataset.index);
    const item = snapshot.playlist.items[index];
    if (!item) return;
    showContextMenu(event, queueItemMenu(item, index));
    return;
  }

  const participantRow = event.target.closest(".participant-row");
  if (participantRow && snapshot) {
    const person = snapshot.participants.find((entry) => entry.id === participantRow.dataset.id);
    if (!person) return;
    event.preventDefault();
    const items = [menuButton("Copy name", () => { closePopovers(); copyText(person.name, "Name copied"); })];
    if (person.media?.title) items.push(menuButton("Copy media title", () => { closePopovers(); copyText(person.media.title, "Title copied"); }));
    const actions = participantActions(person);
    if (actions.length) items.push(menuSeparator(), ...actions);
    showContextMenu(event, items);
    return;
  }

  // Every other area gets a menu for what it shows. Items mirror the visible
  // controls, so their enabled state follows the same permissions.
  const act = (task) => () => { closePopovers(); task(); };
  const open = (items) => {
    const menu = tidyMenu(items);
    if (!menu.length) return;
    event.preventDefault();
    showContextMenu(event, menu);
  };
  const selectedText = String(getSelection()?.toString() || "").trim();
  const copySelection = selectedText ? [menuButton("Copy", act(() => copyText(selectedText, "Copied")), { hint: "Ctrl+C" }), menuSeparator()] : [];
  const windowItems = () => document.body.dataset.platform === "mac" ? [] : [
    menuSeparator(),
    menuButton("Minimize", act(() => wails?.Window?.Minimise())),
    menuButton($("window-maximise").dataset.maximised === "true" ? "Restore" : "Maximize", act(() => wails?.Window?.ToggleMaximise())),
    menuButton("Close window", act(() => wails?.Window?.Close()))
  ];
  const chatFilterItems = () => [
    ["all", "Show everything"], ["chat", "Chat only"], ["activity", "Activity only"],
    ...($("stream-chat-filter").classList.contains("hidden") ? [] : [["stream", "Broadcast chat"]]),
  ].map(([value, label]) => menuButton(label, act(() => document.querySelector(`[data-chat-filter="${value}"]`)?.click()), { checked: chatFilter === value }));
  const clearChatItem = () => menuButton("Clear feed", act(() => $("clear-chat").click()), { disabled: chatFilter === "stream" ? !streamChat.entries.length : !timeline.length });

  if (event.target.closest("#wheel-dialog")) {
    open([
      ...copySelection,
      menuButton("Spin again", act(() => $("wheel-spin-again").click()), { disabled: $("wheel-spin-again").disabled }),
      menuButton("Close", act(dismissWheelWindow), { hint: "Esc" })
    ]);
    return;
  }

  if (event.target.closest("dialog[open]")) {
    open([...copySelection, menuButton("Close", act(() => event.target.closest("dialog").close()), { hint: "Esc" })]);
    return;
  }

  const timelineRow = event.target.closest(".chat-msg-row, .activity-msg-row");
  if (timelineRow && snapshot) {
    const entry = timelineRows.get(timelineRow);
    const isChat = entry?.kind === "chat";
    const text = isChat ? entry.value.message : entry ? activityDescription(entry.value) : timelineRow.textContent;
    open([
      ...copySelection,
      menuButton(isChat ? "Copy message" : "Copy text", act(() => copyText(text, "Copied"))),
      isChat ? menuButton("Copy author name", act(() => copyText(entry.value.participantName, "Name copied"))) : null,
      menuSeparator(), ...chatFilterItems(), menuSeparator(), clearChatItem()
    ]);
    return;
  }

  if (event.target.closest("#inspector-chat-panel") && snapshot) {
    open([...copySelection, ...chatFilterItems(), menuSeparator(), clearChatItem()]);
    return;
  }

  if (event.target.closest("#playlist-panel") && snapshot) {
    const allowed = canControl(), count = snapshot.playlist.items.length;
    open([
      ...copySelection,
      menuButton("Add media files…", act(() => chooseFiles()), { disabled: !allowed, hint: "Ctrl+O" }),
      menuButton("Add folder…", act(() => $("add-folder").click()), { disabled: !allowed }),
      menuButton("Add URL…", act(() => { setMediaDrawer(true); }), { disabled: !allowed }),
      menuSeparator(),
      menuButton("Spin the wheel", act(openWheelWindow), { disabled: !allowed || count < 2 }),
      menuButton("Shuffle upcoming", act(() => $("shuffle-playlist").click()), { disabled: !allowed || upcomingCount() < 2 }),
      menuButton("Shuffle entire queue", act(() => $("shuffle-all").click()), { disabled: !allowed || count < 2 }),
      menuSeparator(),
      menuButton("Load queue from file…", act(loadPlaylistFromFile), { disabled: !allowed }),
      menuButton("Save queue to file…", act(() => $("save-playlist-file").click()), { disabled: !count }),
      menuButton("Copy queue as text", act(() => $("save-playlist").click()), { disabled: !count }),
      menuSeparator(),
      menuButton("Undo last queue change", act(() => $("undo-playlist").click()), { disabled: !allowed || !canUndoPlaylist }),
      menuButton("Clear queue…", act(() => $("clear-playlist").click()), { disabled: !allowed || !count, danger: true })
    ]);
    return;
  }

  if (event.target.closest("#inspector-participants-panel") && snapshot) {
    open([
      ...copySelection,
      menuButton("Copy invite link", act(() => $("copy-invite").click())),
      menuSeparator(),
      ...roomModeMenuItems()
    ]);
    return;
  }

  if (event.target.closest("#now-playing-drop") && snapshot) {
    const allowed = canControl(), media = referenceMedia(), paused = snapshot.playback.paused;
    const rate = Number(snapshot.playback.rate || 1), skip = Number(preferences.skipSeconds || 10);
    const title = $("media-title").title, source = selectedSourceURL();
    const speedAllowed = allowed && rateRange.supported;
    open([
      ...copySelection,
      menuButton(paused ? "Play" : "Pause", act(() => $("pause").click()), { disabled: !allowed, hint: "Space" }),
      menuButton(`Back ${skip} seconds`, act(() => $("back-ten").click()), { disabled: !allowed || !media, hint: "←" }),
      menuButton(`Forward ${skip} seconds`, act(() => $("forward-ten").click()), { disabled: !allowed || !media, hint: "→" }),
      menuSeparator(),
      menuButton("Slower", act(() => stepPlaybackRate(-1)), { disabled: !speedAllowed || rate <= rateRange.min, hint: "<" }),
      menuButton("Faster", act(() => stepPlaybackRate(1)), { disabled: !speedAllowed || rate >= rateRange.max, hint: ">" }),
      menuButton("Normal speed", act(() => invoke("SetRate", 1).catch(showError)), { disabled: !speedAllowed || rate === 1 }),
      menuSeparator(),
      menuButton("Copy timestamp", act(() => copyText(formatTime(projectedPlaybackPosition()), "Timestamp copied")), { disabled: !media }),
      menuButton("Copy media title", act(() => copyText(title, "Title copied")), { disabled: !media }),
      /^https?:\/\//i.test(source) ? menuButton("Copy video URL", act(() => copyText(source, "URL copied"))) : null
    ]);
    return;
  }

  if (event.target.closest(".app-command-bar, .window-titlebar") && snapshot) {
    open([
      ...copySelection,
      menuButton("Copy invite link", act(() => $("copy-invite").click())),
      menuSeparator(),
      menuButton("Server & session info…", act(() => $("stats-open-session").click())),
      menuButton("Preferences…", act(openPreferences), { hint: "Ctrl+," }),
      menuSeparator(),
      menuButton(leaveLabel(), act(() => leaveRoomWithConfirmation().catch(showError)), { danger: true }),
      ...windowItems()
    ]);
    return;
  }

  if (event.target.closest("#connect-view, .window-titlebar") && !snapshot) {
    const joining = !$("join-form").classList.contains("hidden");
    open([
      ...copySelection,
      menuButton("Join a room", act(() => switchConnectMode("join")), { checked: joining }),
      menuButton("Host a room", act(() => switchConnectMode("host")), { checked: !joining }),
      menuSeparator(),
      menuButton("Paste invite link", act(() => {
        switchConnectMode("join");
        const input = $("join-invite");
        input.focus();
        pasteIntoControl(input, 0, input.value.length, input.value);
      })),
      menuButton("Switch theme", act(cycleTheme)),
      menuButton("Preferences…", act(openPreferences), { hint: "Ctrl+," }),
      ...windowItems()
    ]);
    return;
  }

  if (!snapshot && !selectedText) return;
  open([
    ...copySelection,
    snapshot ? menuButton("Copy invite link", act(() => $("copy-invite").click())) : null,
    snapshot ? menuButton("Preferences…", act(openPreferences), { hint: "Ctrl+," }) : null
  ]);
});

// External file drops from Wails and browser drop
document.addEventListener("dragenter", (event) => {
  if (event.dataTransfer?.types?.includes("Files")) {
    if (!dragDepth++) {
      const blocked = addingBlocked();
      $("drop-title").textContent = blocked ? "Can't add files" : "Drop files or folders";
      $("drop-hint").textContent = blocked || (snapshot ? "They're added to the shared queue. Drop one file on the player bar to play it now."
        : "They're added to the queue once you join or host a room.");
    }
    document.body.classList.add("drag-active");
  }
});
document.addEventListener("dragleave", () => {
  dragDepth = Math.max(0, dragDepth - 1);
  if (!dragDepth) document.body.classList.remove("drag-active");
});
document.addEventListener("dragover", (event) => event.preventDefault());
document.addEventListener("drop", async (event) => {
  event.preventDefault();
  dragDepth = 0;
  document.body.classList.remove("drag-active");
  if (draggedPlaylistIndex >= 0) return;
  const paths = [...(event.dataTransfer?.files || [])].map((file) => file.path).filter(Boolean);
  if (paths.length) {
    addDroppedPaths(paths, Boolean(event.target.closest("#now-playing-drop")));
    return;
  }
  const value = event.dataTransfer?.getData("text/uri-list") || event.dataTransfer?.getData("text/plain") || "";
  if (/^https?:\/\//i.test(value.trim())) {
    if (!snapshot) { showToast("Join or host a room before adding a link", "error"); return; }
    if (addingBlocked()) { showToast(addingBlocked(), "error"); return; }
    const edit = queueEdit();
    try {
      const source = value.trim(), info = await queueableYouTubeInfo(source);
      await appendToPlaylist([{ id: "", label: info?.title || playlistSourceLabel(source), source, url: "", channel: info?.channel || "", media: null, durationSeconds: Number(info?.duration) || 0 }], edit);
    } catch (error) { showError(error); }
  }
});

// A drop always has a visible outcome: added, kept for the next room, or a
// message that says why not.
function addDroppedPaths(paths, playImmediately) {
  if (!paths.length) return;
  if (!snapshot) {
    pendingLaunchPaths = [...new Set([...pendingLaunchPaths, ...paths])];
    addPendingLaunchPaths();
  } else if (addingBlocked()) showToast(addingBlocked(), "error");
  else void addMediaPaths(paths, { playImmediately });
}

function receiveFileDrop(paths, target) {
  dragDepth = 0;
  document.body.classList.remove("drag-active");
  addDroppedPaths(paths || [], target?.id === "now-playing-drop");
}

// Availability and streaming support change with the playlist or the
// connection, not with every room event.
let connectionEpoch = 0;
let availabilityKey = "";
let streamingCheckEpoch = -1;
function receive(event) {
  // Outside a room only connection changes and the hosted server's failures
  // matter; anything else is a late event from the room that was left.
  if (!roomOpen && !event.connection && event.error?.code !== "local_server") return;
  if (event.connection) {
    setConnection(event.connection);
    if (event.connection.state === "connected") {
      connectionEpoch++;
      refreshStreamingSupport();
    }
    if (event.connection.state === "disconnected") {
      streamingAvailable = false;
      bansAvailable = false;
      streamState = { state: "idle", offerId: "", route: "" };
    }
  }
  if (event.snapshot) {
    snapshot = normalizeSnapshot(event.snapshot);
    render();
    const nextAvailabilityKey = `${connectionEpoch}|${snapshot.playlist.revision}|${snapshot.playlist.items.length}`;
    if (nextAvailabilityKey !== availabilityKey) {
      availabilityKey = nextAvailabilityKey;
      refreshAvailability();
      refreshUndo();
    }
    if (!streamingAvailable && streamingCheckEpoch !== connectionEpoch) {
      streamingCheckEpoch = connectionEpoch;
      refreshStreamingSupport();
    }
    if (event.snapshot.playlistWheel) showWheel(event.snapshot.playlistWheel, event.serverNowUnixMs);
  }
  if (event.stream) {
    const next = event.stream;
    if (next.totalBytes) {
      // Progress ticks only refresh the badge, and a tick that arrives after
      // the stream ended is ignored.
      if (streamState.state === "active" && streamState.offerId === next.offerId) {
        Object.assign(streamState, {
          cachedBytes: next.cachedBytes || 0, totalBytes: next.totalBytes, bytesPerSecond: next.bytesPerSecond || 0,
          cachedRanges: next.cachedRanges || [], route: next.route || streamState.route, error: next.error || "",
        });
        if (snapshot) renderMediaKind(referenceMedia());
        renderStreamCache();
      }
    } else {
      streamState = { state: next.state || "idle", offerId: next.offerId || "", route: next.route || "" };
      if (snapshot) render();
    }
  }
  if (event.sync) {
    syncStatus = { state: event.sync.state || "idle", driftSeconds: Number(event.sync.driftSeconds) || 0 };
    if (snapshot) renderSyncBadge();
  }
  if (event.youtube) applyYouTubePlaying(event.youtube);
  if (event.player) {
    playerOpen = Boolean(event.player.open);
    renderOpenPlayer();
  }
  if (event.precache) refreshPrecache();
  if (event.wheel) showWheel(event.wheel, event.serverNowUnixMs);
  if (event.streamChat) receiveStreamChat(event.streamChat);
  if (event.chat) addChat(event.chat);
  if (event.activity) addActivity(event.activity);
  if (event.error?.code === "kicked") {
    void leaveRoomAfterKick(event.error.message);
    return;
  }
  if (event.error) {
    if (["stream_connect", "stream_player", "stream_open", "stream_identity", "stream_unavailable"].includes(event.error.code)) {
      streamState = { state: "idle", offerId: "", route: "" };
      if (snapshot) render();
    }
    showError(event.error.message);
  }
}

// Global keyboard shortcuts
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    // Only the topmost dialog closes; the confirmation sits above the others.
    event.preventDefault();
    if ($("confirm-dialog").open) $("confirm-dialog").close("");
    else if ($("update-dialog").open) $("update-dialog").close();
    else if ($("wheel-dialog").open) dismissWheelWindow();
    else if ($("settings-dialog").open) $("settings-dialog").close();
    else if (!streamDrawer.classList.contains("hidden")) $("close-stream-drawer").click();
    return;
  }
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k" &&
      !document.querySelector("dialog[open]:not(#settings-dialog)") && !openPopover()) {
    event.preventDefault();
    if (!$("settings-dialog").open) openPreferences();
    settingsSearch.focus();
    settingsSearch.select();
    return;
  }
  if ((event.ctrlKey || event.metaKey) && event.key === "," && !document.querySelector("dialog[open]") && !openPopover()) {
    event.preventDefault();
    openPreferences();
    return;
  }
  // Playback shortcuts belong to the room view, not to an open dialog or menu,
  // and Space or Enter on a focused button activates that button.
  if (!snapshot || event.target.matches("input, select, textarea") || event.target.isContentEditable) return;
  if (document.querySelector("dialog[open]") || openPopover()) return;
  if (event.code === "Space" && event.target.closest("button, a, [role=button], [role=menuitem], [tabindex]:not(body)")) return;
  if (event.code === "Space" && canControl()) { event.preventDefault(); if (!event.repeat) $("pause").click(); }
  if (event.key === "ArrowLeft" && canControl()) { event.preventDefault(); $("back-ten").click(); }
  if (event.key === "ArrowRight" && canControl()) { event.preventDefault(); $("forward-ten").click(); }
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "o" && canControl()) { event.preventDefault(); chooseFiles(); }
  if (!event.ctrlKey && !event.metaKey && !event.altKey && (event.key === ">" || event.key === "<")) { event.preventDefault(); stepPlaybackRate(event.key === ">" ? 1 : -1); }
});

function cancelWindowClose() {
  return invoke("CancelWindowClose").catch(showError);
}

async function pauseBeforeQuit() {
  if (preferences.pauseOnLeave && snapshot && canControl() && !snapshot.playback.paused) {
    try { await invoke("SetPaused", true); } catch (_) {}
  }
}

if (wails?.Events) {
  wails.Events.On("faro:event", (event) => receive(event.data));
  wails.Events.On("faro:file-drop", (event) => receiveFileDrop(event.data?.paths, event.data?.target));
  wails.Events.On("faro:window-state", (event) => setWindowState(event.data));
  wails.Events.On("faro:window-chrome", (event) => {
    if (!event.data) return;
    windowChrome = { ...windowChrome, ...event.data };
    applyWindowChrome();
  });
  wails.Events.On("faro:open-files", () => { void collectLaunchPaths();
void collectLaunchInvite(); });
  wails.Events.On("faro:open-invite", () => { void collectLaunchInvite(); });
  // The backend asks the page to finish a quit that leaves a room; ask is
  // false once the user has turned the question off.
  // The first time the window is closed, ask whether Faro keeps running in
  // the tray. Escape leaves the window open.
  wails.Events.On("faro:ask-close", async (event) => {
    const hosting = event.data?.hosting ?? hosted.running;
    const consequence = hosting ? `Quitting ends the room. ${endRoomMessage()}`
      : snapshot ? "Quitting takes you out of this room." : "Quitting stops Faro.";
    const answer = await askChoice("Close Faro?",
      `Keep Faro in the tray to continue running in the background. ${consequence}`,
      { acceptLabel: hosting ? "End room and quit" : "Quit Faro", alternate: { label: "Keep in tray" },
        remember: true, rememberLabel: "Remember my window close choice" });
    if (answer !== "accept" && answer !== "alternate") return cancelWindowClose();
    const remember = $("confirm-remember").checked;
    if (answer === "accept") await pauseBeforeQuit();
    invoke("CloseWindow", answer === "alternate", remember).then(refreshTrayStatus).catch(showError);
  });
  wails.Events.On("faro:confirm-quit", async (event) => {
    const hosting = Boolean(event.data?.hosting);
    if (event.data?.ask !== false) {
      if (hosting) {
        if (!await confirmLeaveRoom(true)) return cancelWindowClose();
      } else {
        const quit = await askConfirmation("Quit Faro?", "Quitting takes you out of the room.", "Quit", { remember: true });
        if (!quit) return cancelWindowClose();
        if ($("confirm-remember").checked) await setConfirmQuit(false).catch(showError);
      }
    }
    await pauseBeforeQuit();
    invoke("Quit").catch(showError);
  });
}

setInterval(() => {
  if (document.hidden || !snapshot || snapshot.playback.paused || connectionState !== "connected" || isScrubbing) return;
  renderPlaybackPosition(projectedPlaybackPosition());
}, 250);

// Startup. On Linux the window stays hidden until WindowReady, so everything
// the first frame shows is settled before it is revealed.
// During the first minute, a stall of this page (which also moves the window
// by its title bar) is written to the diagnostics log, so a slow start can be
// traced to the page or to the window around it.
if (hasBackend) {
  const watchStarted = performance.now();
  let lastTick = watchStarted;
  const stallWatch = setInterval(() => {
    const now = performance.now();
    const blocked = now - lastTick - 100;
    lastTick = now;
    if (blocked >= 300 && document.visibilityState === "visible") invoke("ReportStall", Math.round(blocked)).catch(() => {});
    if (now - watchStarted > 60000) clearInterval(stallWatch);
  }, 100);
}
applyPreferences();
await Promise.all([
  configurePlayerOptions(),
  loadWindowChrome(),
  hasBackend ? invoke("Version").then((value) => { appVersion = value; }).catch(() => {}) : null,
  hasBackend ? wails?.Window?.IsMaximised?.().then((maximised) => setWindowState({ maximised })).catch(() => {}) : null
]);
$("version").textContent = appVersion;
applyWindowChrome();
hydrateConnectForms();
enhanceAllSelects();
bindSubstituteDialog();
$("open-player").addEventListener("click", openPlayer);
applyPreferences();
renderMediaDirectories();
renderConnectionInfo();
if (hasBackend) invoke("WindowReady").catch(() => {});
void collectLaunchPaths();
// Only WebKitGTK offers a choice of rendering path.
if (hasBackend && document.body.dataset.platform === "linux") {
  invoke("HardwareAcceleration").then((enabled) => {
    $("hardware-acceleration").checked = Boolean(enabled);
    $("hardware-acceleration-row").classList.remove("hidden");
  }).catch(() => {});
}
async function refreshQuitConfirmation() {
  if (!hasBackend) return;
  try {
    $("confirm-quit").checked = Boolean(await invoke("ConfirmQuit"));
    $("confirm-quit-row").classList.remove("hidden");
  } catch {}
}
async function setConfirmQuit(enabled) {
  await invoke("SetConfirmQuit", enabled);
  $("confirm-quit").checked = enabled;
}
void refreshQuitConfirmation();
$("confirm-quit").onchange = (event) => {
  setConfirmQuit(event.target.checked)
    .catch((error) => { event.target.checked = !event.target.checked; showError(error); });
};
async function refreshTrayStatus() {
  if (!hasBackend) return;
  try {
    const status = await invoke("TrayStatus");
    $("close-to-tray").checked = Boolean(status.closeToTray);
    $("close-to-tray-hint").textContent = status.available
      ? "Closing the window keeps rooms, hosting and shared files running. Quit from the tray icon."
      : "No system tray found, so closing the window quits Faro. On GNOME, enable the AppIndicator extension.";
    $("close-to-tray-row").classList.remove("hidden");
  } catch {}
}
void refreshTrayStatus();
$("close-to-tray").onchange = (event) => {
  invoke("SetCloseToTray", event.target.checked)
    .catch((error) => { event.target.checked = !event.target.checked; showError(error); });
};
$("hardware-acceleration").onchange = (event) => {
  invoke("SetHardwareAcceleration", event.target.checked)
    .then(() => showToast("Restart Faro to apply the rendering change"))
    .catch((error) => { event.target.checked = !event.target.checked; showError(error); });
};
void startUpdates();
