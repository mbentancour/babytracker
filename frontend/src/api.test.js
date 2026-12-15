import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { api } from "./api";

// A request that outright *fails* has always settled fine. The failure this
// suite covers is the one that doesn't: a connection that is accepted and then
// simply never answered, which before the timeout left the promise pending
// forever and the app stuck on its loading spinner.
function abortError() {
  return Object.assign(new Error("The operation was aborted."), { name: "AbortError" });
}

// Stands in for a server that accepts the connection and never responds.
// Only ever settles when the caller's abort signal fires.
function hangingFetch() {
  return vi.fn((_url, options = {}) =>
    new Promise((_resolve, reject) => {
      const { signal } = options;
      if (!signal) return; // no signal => hangs forever, which is the old behaviour
      if (signal.aborted) return reject(abortError());
      signal.addEventListener("abort", () => reject(abortError()));
    }),
  );
}

function jsonFetch(body, { status = 200 } = {}) {
  return vi.fn(async () => ({
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
    text: async () => JSON.stringify(body),
  }));
}

// Stands in for a server that does slow work before it answers: it responds
// after `delayMs`, unless the caller has given up by then.
function slowFetch(delayMs, body) {
  return vi.fn((_url, options = {}) =>
    new Promise((resolve, reject) => {
      const timer = setTimeout(
        () => resolve({ ok: true, status: 200, json: async () => body, text: async () => JSON.stringify(body) }),
        delayMs,
      );
      options.signal?.addEventListener("abort", () => {
        clearTimeout(timer);
        reject(abortError());
      });
    }),
  );
}

describe("api request timeouts", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("resolves normally when the server answers", async () => {
    vi.stubGlobal("fetch", jsonFetch({ demo_mode: false }));

    await expect(api.getConfig()).resolves.toEqual({ demo_mode: false });
  });

  it("clears its timer once a request settles", async () => {
    vi.stubGlobal("fetch", jsonFetch({ results: [] }));

    await api.getChildren();

    // A leaked timeout would keep firing (and, in a real browser, keep an
    // abort controller alive) long after the request is done.
    expect(vi.getTimerCount()).toBe(0);
  });

  it("rejects a stalled request instead of hanging forever", async () => {
    vi.stubGlobal("fetch", hangingFetch());

    const pending = api.getChildren();
    // Attach the assertion before advancing so the rejection is never unhandled
    const assertion = expect(pending).rejects.toThrow(/timed out/i);

    await vi.advanceTimersByTimeAsync(15000);
    await assertion;
  });

  it("applies the timeout to the config request that gates boot", async () => {
    vi.stubGlobal("fetch", hangingFetch());

    const assertion = expect(api.getConfig()).rejects.toThrow(/timed out/i);

    await vi.advanceTimersByTimeAsync(15000);
    await assertion;
  });

  it("does not hold uploads to the short request timeout", async () => {
    vi.stubGlobal("fetch", hangingFetch());

    let settled = false;
    const upload = api
      .uploadPhotos(1, [new File(["x"], "a.jpg", { type: "image/jpeg" })])
      .catch(() => { settled = true; });

    // A bulk photo upload legitimately runs well past the 15s request budget.
    await vi.advanceTimersByTimeAsync(60000);
    expect(settled).toBe(false);

    // It still has a ceiling, so a dead socket eventually fails rather than
    // hanging for the life of the tab.
    await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
    await upload;
    expect(settled).toBe(true);
  });

  // An update is answered only once the server has downloaded the new version,
  // 20 MB and more. On a slow link that runs past the 15s request budget, and
  // giving up there told the user the update had failed while the server went
  // on to finish it and restart.
  it("waits for a slow update instead of calling it failed", async () => {
    vi.stubGlobal("fetch", slowFetch(22000, { message: "Update applied." }));

    const update = api.applyUpdate("v9.9.9");
    await vi.advanceTimersByTimeAsync(22000);

    await expect(update).resolves.toEqual({ message: "Update applied." });
    expect(vi.getTimerCount()).toBe(0);
  });

  it("does not hold an update to the short request timeout", async () => {
    vi.stubGlobal("fetch", hangingFetch());

    let settled = false;
    const update = api.applyUpdate("v9.9.9").catch(() => { settled = true; });

    await vi.advanceTimersByTimeAsync(60000);
    expect(settled).toBe(false);

    // Like an upload it still has a ceiling, for a socket that died.
    await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
    await update;
    expect(settled).toBe(true);
  });

  it("still holds the check for a newer version to the request timeout", async () => {
    vi.stubGlobal("fetch", hangingFetch());

    const assertion = expect(api.checkUpdate()).rejects.toThrow(/timed out after 15000ms/i);

    await vi.advanceTimersByTimeAsync(15000);
    await assertion;
  });

  it("keeps an update's time limit out of what it hands to fetch", async () => {
    const fetchMock = jsonFetch({ message: "Update applied." });
    vi.stubGlobal("fetch", fetchMock);

    await api.applyUpdate("v9.9.9");

    const [url, options] = fetchMock.mock.calls[0];
    expect(url).toMatch(/system\/update\/apply$/);
    expect(options.method).toBe("POST");
    expect(JSON.parse(options.body)).toEqual({ tag: "v9.9.9" });
    expect(options).not.toHaveProperty("timeoutMs");
  });

  it("surfaces a non-abort failure unchanged", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new TypeError("Failed to fetch"); }));

    await expect(api.getChildren()).rejects.toThrow("Failed to fetch");
  });

  // Creating a backup and the Baby Buddy import are answered only once the
  // server has finished the whole job: the database and every photo packed and
  // uploaded, or everything fetched from Baby Buddy and saved. Giving up after
  // the 15s request budget called the job failed and offered its button again
  // while the server carried on, so a second press started a second backup, or
  // imported every child a second time.
  describe.each([
    {
      name: "creating a backup",
      call: () => api.createBackup([1], { 1: "pass" }),
      path: /\/backups\/$/,
      sent: { destination_ids: [1], passphrases: { 1: "pass" } },
      answer: { results: [{ destination_id: 1, destination: "Local", filename: "backup.tar.gz" }] },
    },
    {
      name: "the Baby Buddy import",
      call: () => api.importFromBabyBuddy("http://192.168.1.100:8000", "key"),
      path: /\/import\/babybuddy$/,
      sent: { url: "http://192.168.1.100:8000", token: "key" },
      answer: { status: "completed", stats: { children: 1, feedings: 2920 } },
    },
  ])("$name", ({ call, path, sent, answer }) => {
    it("waits for a slow answer instead of calling it failed", async () => {
      vi.stubGlobal("fetch", slowFetch(22000, answer));

      const assertion = expect(call()).resolves.toEqual(answer);
      await vi.advanceTimersByTimeAsync(22000);

      await assertion;
      expect(vi.getTimerCount()).toBe(0);
    });

    it("is not held to the short request timeout", async () => {
      vi.stubGlobal("fetch", hangingFetch());

      let settled = false;
      const pending = call().catch(() => { settled = true; });

      await vi.advanceTimersByTimeAsync(60000);
      expect(settled).toBe(false);

      // Like an upload it still has a ceiling, for a socket that died.
      await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
      await pending;
      expect(settled).toBe(true);
    });

    it("sends what it sent before, without the time limit", async () => {
      const fetchMock = jsonFetch(answer);
      vi.stubGlobal("fetch", fetchMock);

      await call();

      const [url, options] = fetchMock.mock.calls[0];
      expect(url).toMatch(path);
      expect(options.method).toBe("POST");
      expect(JSON.parse(options.body)).toEqual(sent);
      expect(options).not.toHaveProperty("timeoutMs");
    });
  });

  it("still holds listing the backups to the request timeout", async () => {
    vi.stubGlobal("fetch", hangingFetch());

    const assertion = expect(api.getBackups()).rejects.toThrow(/timed out after 15000ms/i);

    await vi.advanceTimersByTimeAsync(15000);
    await assertion;
  });
});

// Session handling under Home Assistant ingress.
//
// The add-on runs in an iframe where the browser regularly drops the refresh
// cookie. Persisting only the access token bought an hour before renewal fell
// back on that same cookie, so households were signed out roughly hourly; and
// because any 4xx from /auth/refresh counted as "session gone", a 429 from the
// rate-limit bucket the whole household shared did the same thing instantly.
describe("session persistence and refresh", () => {
  let mod;

  // Fresh module per test: api.js holds the tokens in module scope.
  beforeEach(async () => {
    vi.resetModules();
    localStorage.clear();
    mod = await import("./api");
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  // Response shapes for the auth endpoints.
  const session = (n) => ({
    access_token: `access-${n}`,
    token_type: "Bearer",
    expires_in: 3600,
    refresh_token: `refresh-${n}`,
  });

  const statusFetch = (status, body = {}) =>
    vi.fn(async () => ({
      ok: status >= 200 && status < 300,
      status,
      json: async () => body,
      text: async () => JSON.stringify(body),
    }));

  it("persists both tokens when ingress persistence is on", async () => {
    mod.enableTokenPersistence();
    vi.stubGlobal("fetch", statusFetch(200, session(1)));

    await mod.api.login("parent", "pw");

    expect(localStorage.getItem("babytracker_access_token")).toBe("access-1");
    // The whole point: without this the session dies with the access token.
    expect(localStorage.getItem("babytracker_refresh_token")).toBe("refresh-1");
  });

  it("does not persist anything outside ingress", async () => {
    // enableTokenPersistence() is never called — the cookie is the session.
    vi.stubGlobal("fetch", statusFetch(200, { access_token: "a", token_type: "Bearer", expires_in: 3600 }));

    await mod.api.login("parent", "pw");

    expect(localStorage.getItem("babytracker_access_token")).toBeNull();
    expect(localStorage.getItem("babytracker_refresh_token")).toBeNull();
  });

  it("sends the persisted refresh token in the refresh body", async () => {
    localStorage.setItem("babytracker_refresh_token", "stored-refresh");
    mod.enableTokenPersistence();

    const fetchMock = statusFetch(200, session(2));
    vi.stubGlobal("fetch", fetchMock);

    await mod.bootstrapSession(1);

    const [, options] = fetchMock.mock.calls[0];
    expect(JSON.parse(options.body)).toEqual({ refresh_token: "stored-refresh" });
    // ...and the rotated token replaces the old one.
    expect(localStorage.getItem("babytracker_refresh_token")).toBe("refresh-2");
  });

  it("picks up tokens persisted by an earlier page load", async () => {
    localStorage.setItem("babytracker_access_token", "from-last-time");
    mod.enableTokenPersistence();
    expect(mod.getAccessToken()).toBe("from-last-time");
  });

  it("treats 401 on refresh as a dead session", async () => {
    localStorage.setItem("babytracker_refresh_token", "stored-refresh");
    mod.enableTokenPersistence();
    vi.stubGlobal("fetch", statusFetch(401, { error: "no refresh token" }));

    expect(await mod.bootstrapSession(1)).toBe("expired");
  });

  // The regression this whole change exists to prevent.
  it("treats 429 on refresh as transient, not as a dead session", async () => {
    localStorage.setItem("babytracker_access_token", "access-1");
    localStorage.setItem("babytracker_refresh_token", "stored-refresh");
    mod.enableTokenPersistence();
    vi.stubGlobal("fetch", statusFetch(429, { error: "too many requests" }));

    expect(await mod.bootstrapSession(1)).toBe("transient");
    // Crucially the stored session survives, so the next attempt can use it.
    expect(localStorage.getItem("babytracker_refresh_token")).toBe("stored-refresh");
    expect(localStorage.getItem("babytracker_access_token")).toBe("access-1");
  });

  it("does not sign the user out when a rate-limited refresh interrupts a request", async () => {
    localStorage.setItem("babytracker_access_token", "access-1");
    localStorage.setItem("babytracker_refresh_token", "stored-refresh");
    mod.enableTokenPersistence();

    let authRequired = false;
    mod.setOnAuthRequired(() => { authRequired = true; });

    // The data call 401s (expired access token), then the refresh is throttled.
    vi.stubGlobal("fetch", vi.fn(async (url) => {
      const status = String(url).includes("/auth/refresh") ? 429 : 401;
      return {
        ok: false,
        status,
        json: async () => ({}),
        text: async () => "",
      };
    }));

    await expect(mod.api.getChildren()).rejects.toThrow(/429/);
    expect(authRequired).toBe(false);
    expect(localStorage.getItem("babytracker_refresh_token")).toBe("stored-refresh");
  });

  it("does sign the user out when the refresh is genuinely rejected", async () => {
    localStorage.setItem("babytracker_access_token", "access-1");
    localStorage.setItem("babytracker_refresh_token", "stored-refresh");
    mod.enableTokenPersistence();

    let authRequired = false;
    mod.setOnAuthRequired(() => { authRequired = true; });

    vi.stubGlobal("fetch", statusFetch(401, {}));

    await expect(mod.api.getChildren()).rejects.toThrow(/Authentication required/);
    expect(authRequired).toBe(true);
    expect(localStorage.getItem("babytracker_access_token")).toBeNull();
    expect(localStorage.getItem("babytracker_refresh_token")).toBeNull();
  });

  // Multipart uploads (photos, backup restores, the Nara import) take their
  // own path, which has to refresh an expired token just the same.
  it("refreshes an expired token and retries an upload once", async () => {
    mod.setAccessToken("access-1");
    const reply = (status, body) => ({
      ok: status >= 200 && status < 300,
      status,
      json: async () => body,
      text: async () => JSON.stringify(body),
    });
    let uploads = 0;
    const fetchMock = vi.fn(async (url) => {
      if (String(url).includes("/auth/refresh")) return reply(200, session(2));
      uploads += 1;
      return uploads === 1 ? reply(401, { error: "token expired" }) : reply(200, { stats: { feedings: 1 } });
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(mod.api.previewNaraImport(new File(["x"], "a.csv"), "metric")).resolves.toEqual({ stats: { feedings: 1 } });

    const sent = fetchMock.mock.calls.filter(([url]) => String(url).includes("/import/nara/preview"));
    expect(sent).toHaveLength(2);
    expect(sent[0][1].headers.Authorization).toBe("Bearer access-1");
    expect(sent[1][1].headers.Authorization).toBe("Bearer access-2");
    expect(sent[1][1].body).toBe(sent[0][1].body);
  });

  it("signs the user out when the refresh behind an upload is rejected", async () => {
    mod.setAccessToken("access-1");
    let authRequired = false;
    mod.setOnAuthRequired(() => { authRequired = true; });
    vi.stubGlobal("fetch", statusFetch(401, { error: "unauthorized" }));

    await expect(mod.api.previewNaraImport(new File(["x"], "a.csv"), "metric")).rejects.toMatchObject({ status: 401 });
    expect(authRequired).toBe(true);
    expect(mod.getAccessToken()).toBeNull();
  });

  // A password change ends every session of the account, the one it was made
  // from included; the answer carries the session to go on with.
  it("goes on with the session a password change answers with", async () => {
    mod.enableTokenPersistence();
    vi.stubGlobal("fetch", statusFetch(200, session(1)));
    await mod.api.login("parent", "pw");

    const fetchMock = statusFetch(200, session(2));
    vi.stubGlobal("fetch", fetchMock);
    await mod.api.changePassword("pw", "new-pw");

    const [url, options] = fetchMock.mock.calls[0];
    expect(String(url)).toContain("/users/me/password");
    expect(options.headers.Authorization).toBe("Bearer access-1");
    expect(mod.getAccessToken()).toBe("access-2");
    expect(localStorage.getItem("babytracker_refresh_token")).toBe("refresh-2");
  });

  it("keeps its session when an admin resets someone else's password", async () => {
    mod.enableTokenPersistence();
    vi.stubGlobal("fetch", statusFetch(200, session(1)));
    await mod.api.login("admin", "pw");

    vi.stubGlobal("fetch", statusFetch(200, { status: "password reset" }));
    await mod.api.resetUserPassword(7, "new-pw");

    expect(mod.getAccessToken()).toBe("access-1");
    expect(localStorage.getItem("babytracker_refresh_token")).toBe("refresh-1");
  });

  it("hands the refresh token to logout so the server can revoke it", async () => {
    localStorage.setItem("babytracker_refresh_token", "stored-refresh");
    mod.enableTokenPersistence();

    const fetchMock = statusFetch(204, {});
    vi.stubGlobal("fetch", fetchMock);

    await mod.api.logout();

    const [url, options] = fetchMock.mock.calls[0];
    expect(String(url)).toContain("/auth/logout");
    expect(JSON.parse(options.body)).toEqual({ refresh_token: "stored-refresh" });
    expect(localStorage.getItem("babytracker_refresh_token")).toBeNull();
  });
});

describe("Nara import uploads", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  const fields = (form) => Object.fromEntries([...form.entries()].filter(([k]) => k !== "file"));

  // The server reads these names: a renamed birth_date fails every import,
  // and a dropped sex or last name is lost without an error.
  it("sends the import form under the field names the server reads", async () => {
    const fetchMock = jsonFetch({ stats: {} });
    vi.stubGlobal("fetch", fetchMock);
    const file = new File(["x"], "export.csv");

    await api.importFromNara(file, {
      firstName: "Rosa", lastName: "Díaz", birthDate: "2026-08-09", sex: "female",
      unitSystem: "imperial", includeDuplicates: true,
    });

    const [url, options] = fetchMock.mock.calls[0];
    expect(String(url)).toMatch(/\/import\/nara$/);
    expect(options.body.get("file")).toBe(file);
    expect(fields(options.body)).toEqual({
      first_name: "Rosa", last_name: "Díaz", birth_date: "2026-08-09", sex: "female",
      unit_system: "imperial", duplicate_pumping: "import",
      timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    });
  });

  it("sends the preview's units and only the fields a preview reads", async () => {
    const fetchMock = jsonFetch({ stats: {} });
    vi.stubGlobal("fetch", fetchMock);

    await api.previewNaraImport(new File(["x"], "export.csv"), "imperial");

    const [url, options] = fetchMock.mock.calls[0];
    expect(String(url)).toMatch(/\/import\/nara\/preview$/);
    expect(fields(options.body)).toEqual({
      unit_system: "imperial",
      timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    });
  });

  // A Nighp Baby Tracker export is a zip or several CSVs: every file goes
  // under the same field, which the server reads as a list.
  it("sends every file of a Nighp Baby Tracker export", async () => {
    const fetchMock = jsonFetch({ stats: {} });
    vi.stubGlobal("fetch", fetchMock);
    const files = [new File(["x"], "Rosa_sleep.csv"), new File(["y"], "pump.csv")];

    await api.previewNighpImport(files, "metric");
    await api.importFromNighp(files, { firstName: "Rosa", birthDate: "2026-08-09", unitSystem: "metric" });

    const [previewUrl, preview] = fetchMock.mock.calls[0];
    expect(String(previewUrl)).toMatch(/\/import\/nighp-babytracker\/preview$/);
    expect(preview.body.getAll("file")).toEqual(files);
    const [importUrl, run] = fetchMock.mock.calls[1];
    expect(String(importUrl)).toMatch(/\/import\/nighp-babytracker$/);
    expect(run.body.getAll("file")).toEqual(files);
    expect(fields(run.body)).toMatchObject({ first_name: "Rosa", birth_date: "2026-08-09", unit_system: "metric" });
  });
});
