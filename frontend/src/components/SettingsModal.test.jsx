import { describe, it, expect, afterEach, beforeAll, afterAll, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within } from "@testing-library/react";
import { I18nProvider, AVAILABLE_LANGUAGES, translations, interpolate } from "../utils/i18n";
import { PreferencesProvider } from "../utils/preferences";

// Every api call answers with an empty object; Settings' sections cope. A test
// that needs a real answer from one call puts a function under its name here.
const answers = vi.hoisted(() => ({}));
vi.mock("../api", () => ({
  api: new Proxy({}, {
    get: (_, name) =>
      name === "then" ? undefined : (...args) => (answers[name] ? answers[name](...args) : Promise.resolve({})),
  }),
}));

const { default: SettingsModal, DataImportDialog } = await import("./SettingsModal");

// jsdom has no layout, so offsetParent is always null, and the Tab trap
// (which skips controls that aren't rendered by that) would see none.
const offsetParent = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetParent");
beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "offsetParent", {
    configurable: true,
    get() { return this.parentNode; },
  });
});
afterAll(() => Object.defineProperty(HTMLElement.prototype, "offsetParent", offsetParent));
afterEach(cleanup);

const tab = (shiftKey = false) => fireEvent.keyDown(document, { key: "Tab", shiftKey });

describe("DataImportDialog", () => {
  it("takes focus, keeps Tab inside, and gives focus back to the opener", () => {
    const opener = document.createElement("button");
    document.body.appendChild(opener);
    opener.focus();
    const { unmount } = render(
      <>
        <button>Behind</button>
        <DataImportDialog label="Import from Nara Baby" opener={{ current: opener }}>
          <h1 tabIndex={-1}>Import Complete!</h1>
          <input type="file" aria-label="File" />
          <button>Back</button>
        </DataImportDialog>
      </>,
    );
    const file = screen.getByLabelText("File");
    const back = screen.getByRole("button", { name: "Back" });
    expect(screen.getByRole("dialog", { name: "Import from Nara Baby" })).toBeTruthy();
    expect(document.activeElement).toBe(file);

    tab(true); // Shift+Tab from the first control wraps to the last...
    expect(document.activeElement).toBe(back);
    tab(); // ...and Tab from the last to the first.
    expect(document.activeElement).toBe(file);

    // Focus that got out, to the page behind or to <body> when the focused
    // control was disabled, comes back in.
    screen.getByRole("button", { name: "Behind" }).focus();
    tab();
    expect(document.activeElement).toBe(file);
    document.activeElement.blur();
    tab(true);
    expect(document.activeElement).toBe(back);

    // So does Shift+Tab from a focused heading above the first control.
    screen.getByRole("heading").focus();
    tab(true);
    expect(document.activeElement).toBe(back);

    unmount();
    expect(document.activeElement).toBe(opener);
    opener.remove();
  });

  it("opens from Settings → Data over an inert page, without a unit choice", async () => {
    const onUnitSystemChange = vi.fn();
    render(
      <I18nProvider>
        <PreferencesProvider>
          <SettingsModal isAdmin unitSystem="metric" onUnitSystemChange={onUnitSystemChange} children={[{ id: 1, first_name: "Ana" }]} onClose={() => {}} />
        </PreferencesProvider>
      </I18nProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Data" }));
    const opener = await screen.findByRole("button", { name: "Import from Nara Baby" });
    opener.focus();
    fireEvent.click(opener);

    const dialog = screen.getByRole("dialog", { name: "Import from Nara Baby" });
    expect(dialog.contains(document.activeElement)).toBe(true);
    expect(document.querySelector(".settings-page").hasAttribute("inert")).toBe(true);
    // Ana's amounts are labelled with this device's units, so a second baby
    // is saved in them too rather than switching the device.
    expect(screen.queryByLabelText("Save amounts in")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(opener);
    expect(document.querySelector(".settings-page").hasAttribute("inert")).toBe(false);
    expect(onUnitSystemChange).not.toHaveBeenCalled();
  });

  it("holds focus itself while every control is disabled", () => {
    render(
      <DataImportDialog label="Import from Nara Baby" opener={{ current: null }}>
        <button disabled>Importing...</button>
      </DataImportDialog>,
    );
    tab();
    expect(document.activeElement).toBe(screen.getByRole("dialog"));
  });
});

describe("interface choice", () => {
  const open = (props) =>
    render(
      <I18nProvider>
        <PreferencesProvider>
          <SettingsModal unitSystem="metric" children={[]} onClose={() => {}} {...props} />
        </PreferencesProvider>
      </I18nProvider>,
    );
  const options = (select) => [...select.options].map((o) => o.textContent);

  it("lets an account follow the installation's default, and names it", async () => {
    const onUserUiChange = vi.fn().mockResolvedValue();
    open({ userUi: "", defaultUi: "simple", onUserUiChange });
    fireEvent.click(screen.getByRole("button", { name: "Account" }));
    const select = await screen.findByLabelText("Interface");
    expect(options(select)).toEqual(["Default (Simple)", "Full", "Simple", "Timeline"]);
    expect(select.value).toBe("");

    fireEvent.change(select, { target: { value: "full" } });
    expect(onUserUiChange).toHaveBeenCalledWith("full");
  });

  it("shows an account's own choice, and the build's default when none is set anywhere", async () => {
    open({ userUi: "timeline", defaultUi: "", onUserUiChange: vi.fn() });
    fireEvent.click(screen.getByRole("button", { name: "Account" }));
    const select = await screen.findByLabelText("Interface");
    expect(select.value).toBe("timeline");
    expect(options(select)[0]).toBe("Default (Full)");
  });

  it("lets an admin set the default for everyone", async () => {
    const onDefaultUiChange = vi.fn().mockResolvedValue();
    open({ isAdmin: true, defaultUi: "", onDefaultUiChange, onUserUiChange: vi.fn() });
    fireEvent.click(screen.getByRole("button", { name: "Users & Roles" }));
    const select = await screen.findByLabelText("Default interface for everyone");
    // Nothing set yet: it shows what everyone is getting, the build's default.
    expect(select.value).toBe("full");
    expect(options(select)).toEqual(["Full", "Simple", "Timeline"]);

    fireEvent.change(select, { target: { value: "simple" } });
    expect(onDefaultUiChange).toHaveBeenCalledWith("simple");
  });

  it("does not offer it to someone who is not an admin", () => {
    open({ isAdmin: false, defaultUi: "simple", onDefaultUiChange: vi.fn(), onUserUiChange: vi.fn() });
    const users = screen.queryByRole("button", { name: "Users & Roles" });
    if (users) fireEvent.click(users);
    expect(screen.queryByLabelText("Default interface for everyone")).toBeNull();
  });
});

describe("the Updates card in Settings → Server", () => {
  const LANGUAGES = AVAILABLE_LANGUAGES.map(({ code }) => [code]);
  // What the card said when its words were written into the code.
  const ENGLISH = {
    "settings.updates": "Updates",
    "settings.updateCurrent": "Current version:",
    "settings.updateCheck": "Check for updates",
    "settings.updateChecking": "Checking...",
    "settings.updateAvailable": "{{version}} available",
    "settings.updateReleaseNotes": "Release notes",
    "settings.updateTo": "Update to {{version}}",
    "settings.updateApplying": "Applying...",
    "settings.updateConfirm": "Apply the update? BabyTracker will restart and the page will briefly be unavailable.",
    "settings.updateLatest": "You're on the latest version ({{version}}).",
    "settings.updateCheckFailed": "Check failed",
    "settings.updateApplied": "Update applied. Reloading in 5 seconds...",
    "settings.updateFailed": "Update failed",
    "settings.updateUnavailable": "Self-update isn't available here ({{reason}}).",
    "settings.updateUnavailableHow": "Use your platform's upgrade path: {{docker}}, {{helm}}, or re-flash the Pi image.",
    "settings.updateReasonNoBinary": "can't locate binary",
    "settings.updateReasonNotWritable": "binary directory not writable by this user",
    "settings.updateReasonUnknown": "unsupported platform",
  };
  const COMMANDS = { docker: "docker compose pull && up -d", helm: "helm upgrade" };
  const CAN_UPDATE = { current: "v1.0.0", self_update: true, self_update_code: "", self_update_reason: "" };
  const NEWER = { current: "v1.0.0", latest: "v9.9.9", update_available: true, url: "https://example.test/v9.9.9" };

  const say = (locale, key, params) => interpolate(translations[locale][key], params);

  afterEach(() => {
    for (const name of Object.keys(answers)) delete answers[name];
    localStorage.clear();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  // Opens Settings → Server in `locale` on a server that answers `version`,
  // and gives back the Updates card.
  async function openCard(locale, version) {
    localStorage.setItem("babytracker_locale", locale);
    answers.getVersion = () => Promise.resolve(version);
    render(
      <I18nProvider>
        <PreferencesProvider>
          <SettingsModal isAdmin unitSystem="metric" children={[]} onClose={() => {}} />
        </PreferencesProvider>
      </I18nProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: translations[locale]["settings.server"] }));
    const title = await screen.findByRole("heading", { name: say(locale, "settings.updates") });
    // Its first lines wait for the server's answer.
    await within(title.closest(".settings-card")).findByText(version.current);
    return within(title.closest(".settings-card"));
  }

  // The card with a newer version found.
  async function findUpdate(locale) {
    answers.checkUpdate = () => Promise.resolve(NEWER);
    const card = await openCard(locale, CAN_UPDATE);
    fireEvent.click(card.getByRole("button", { name: say(locale, "settings.updateCheck") }));
    const update = await card.findByRole("button", { name: say(locale, "settings.updateTo", { version: "v9.9.9" }) });
    return { card, update };
  }

  // Finds the update and presses its button; `answer` is what the person says
  // to the question that follows, and `outcome` is what the server then does.
  // By default it never answers: a finished update sets a timer that reloads
  // the page five seconds later, and a test should leave none behind.
  async function pressUpdate(locale, answer, outcome = () => new Promise(() => {})) {
    const applyUpdate = (answers.applyUpdate = vi.fn(outcome));
    const ask = vi.fn(() => answer);
    vi.stubGlobal("confirm", ask);
    const { card, update } = await findUpdate(locale);
    fireEvent.click(update);
    return { ask, applyUpdate, card };
  }

  it("says in English what it said before it was translated", () => {
    for (const [key, text] of Object.entries(ENGLISH)) expect(translations.en[key], key).toBe(text);
  });

  it.each(LANGUAGES.filter(([code]) => code !== "en"))("%s: has its own words for all of it", (code) => {
    // German says "Updates" too.
    const same = Object.keys(ENGLISH).filter((key) => translations[code][key] === ENGLISH[key]);
    expect(same).toEqual(code === "de" ? ["settings.updates"] : []);
  });

  it.each(LANGUAGES)("%s: shows the version and offers to look for a newer one", async (code) => {
    const card = await openCard(code, CAN_UPDATE);
    expect(card.getByText(say(code, "settings.updateCurrent"))).toBeTruthy();
    expect(card.getByRole("button", { name: say(code, "settings.updateCheck") })).toBeTruthy();
    expect(card.queryByText(/docker/)).toBeNull();
  });

  it.each(LANGUAGES)("%s: says a newer version is out, links its notes and offers it", async (code) => {
    const { card, update } = await findUpdate(code);
    expect(card.getByText(say(code, "settings.updateAvailable", { version: "v9.9.9" }))).toBeTruthy();
    const notes = card.getByRole("link", { name: `${say(code, "settings.updateReleaseNotes")} ↗` });
    expect(notes.getAttribute("href")).toBe("https://example.test/v9.9.9");
    expect(update.disabled).toBe(false);
  });

  it.each(LANGUAGES)("%s: asks first, in the picked language", async (code) => {
    const { ask, applyUpdate } = await pressUpdate(code, false);
    expect(ask).toHaveBeenCalledTimes(1);
    expect(ask).toHaveBeenCalledWith(translations[code]["settings.updateConfirm"]);
    expect(applyUpdate).not.toHaveBeenCalled();
  });

  it("updates to the version it found on a yes", async () => {
    const { applyUpdate, card } = await pressUpdate("fr", true);
    expect(applyUpdate).toHaveBeenCalledTimes(1);
    expect(applyUpdate).toHaveBeenCalledWith("v9.9.9");
    expect(card.getByRole("button", { name: say("fr", "settings.updateApplying") }).disabled).toBe(true);
  });

  it("changes nothing on a no", async () => {
    const { applyUpdate, card } = await pressUpdate("fr", false);
    expect(applyUpdate).not.toHaveBeenCalled();
    expect(card.getByRole("button", { name: say("fr", "settings.updateTo", { version: "v9.9.9" }) }).disabled).toBe(false);
  });

  it.each(LANGUAGES)("%s: says the update is in and reloads the page five seconds later", async (code) => {
    // The reload is caught, not run: the rest of the timers go on as usual.
    const realSetTimeout = globalThis.setTimeout;
    const later = vi
      .spyOn(globalThis, "setTimeout")
      .mockImplementation((fn, ms, ...rest) => (ms === 5000 ? 0 : realSetTimeout(fn, ms, ...rest)));
    // The server's own sentence is English, so the page says it itself.
    const { card } = await pressUpdate(code, true, () =>
      Promise.resolve({ message: "Update applied. BabyTracker is restarting — refresh the page in ~5 seconds." }),
    );
    expect(await card.findByText(say(code, "settings.updateApplied"))).toBeTruthy();
    expect(card.queryByText(/refresh the page/)).toBeNull();
    expect(later.mock.calls.filter(([, ms]) => ms === 5000)).toHaveLength(1);
  });

  it.each(LANGUAGES)("%s: says the update failed, with the server's reason under it", async (code) => {
    const { card } = await pressUpdate(code, true, () => Promise.reject(new Error('API error 502: {"error":"download failed"}')));
    const failed = await card.findByText(say(code, "settings.updateFailed"), { exact: false });
    expect(failed.textContent).toBe(`${say(code, "settings.updateFailed")}API error 502: {"error":"download failed"}`);
    expect(failed.querySelector("br")).toBeTruthy();
    // It can be tried again.
    expect(card.getByRole("button", { name: say(code, "settings.updateTo", { version: "v9.9.9" }) }).disabled).toBe(false);
  });

  it.each(LANGUAGES)("%s: says so when there is nothing newer", async (code) => {
    answers.checkUpdate = () => Promise.resolve({ current: "v1.0.0", latest: "v1.0.0", update_available: false });
    const card = await openCard(code, CAN_UPDATE);
    fireEvent.click(card.getByRole("button", { name: say(code, "settings.updateCheck") }));
    expect(await card.findByText(say(code, "settings.updateLatest", { version: "v1.0.0" }))).toBeTruthy();
    expect(card.getAllByRole("button")).toHaveLength(1);
  });

  it.each(LANGUAGES)("%s: says the check failed, with the server's reason under it", async (code) => {
    answers.checkUpdate = () => Promise.reject(new Error('API error 502: {"error":"GitHub returned 403"}'));
    const card = await openCard(code, CAN_UPDATE);
    fireEvent.click(card.getByRole("button", { name: say(code, "settings.updateCheck") }));
    const failed = await card.findByText(say(code, "settings.updateCheckFailed"), { exact: false });
    expect(failed.textContent).toBe(`${say(code, "settings.updateCheckFailed")}API error 502: {"error":"GitHub returned 403"}`);
    expect(card.getByRole("button", { name: say(code, "settings.updateCheck") }).disabled).toBe(false);
  });

  describe("on a server that cannot update itself", () => {
    const hint = (card) => card.getByText(/docker/).closest("p");
    const NO_SYSTEMD = {
      current: "v1.0.0",
      self_update: false,
      self_update_code: "no_systemd",
      self_update_reason: "systemd not available — use your platform's upgrade path",
    };

    it.each(LANGUAGES)("%s: says why and what to do instead, and offers no update", async (code) => {
      const card = await openCard(code, NO_SYSTEMD);
      const why = say(code, "settings.updateUnavailable", { reason: translations[code]["settings.updateReasonNoSystemd"] });
      expect(hint(card).textContent).toBe(`${why} ${say(code, "settings.updateUnavailableHow", COMMANDS)}`);
      // The commands are the same in every language, and set as code.
      expect([...hint(card).querySelectorAll("code")].map((c) => c.textContent)).toEqual(Object.values(COMMANDS));
      expect(card.queryByRole("button")).toBeNull();
      // The server's English sentence for the reason is not shown.
      if (code !== "en") expect(hint(card).textContent).not.toContain("systemd not available");
    });

    it("reads as before in English, less the advice the reason gave twice", async () => {
      const card = await openCard("en", NO_SYSTEMD);
      expect(hint(card).textContent).toBe(
        "Self-update isn't available here (systemd not available). Use your platform's upgrade path: docker compose pull && up -d, helm upgrade, or re-flash the Pi image.",
      );
    });

    it.each([
      ["no_systemd", "settings.updateReasonNoSystemd"],
      ["binary_not_found", "settings.updateReasonNoBinary"],
      ["binary_dir_not_writable", "settings.updateReasonNotWritable"],
    ])("translates the reason the server calls %s", async (selfUpdateCode, key) => {
      const card = await openCard("fr", { ...NO_SYSTEMD, self_update_code: selfUpdateCode, self_update_reason: "an English sentence" });
      expect(hint(card).textContent).toContain(`(${translations.fr[key]})`);
      expect(hint(card).textContent).not.toContain("an English sentence");
    });

    it("shows the server's own sentence for a reason it does not know", async () => {
      const card = await openCard("fr", { ...NO_SYSTEMD, self_update_code: "toString", self_update_reason: "blocked by a policy" });
      expect(hint(card).textContent).toContain("(blocked by a policy)");
    });

    it("shows the server's own sentence when an older server sends no code", async () => {
      const card = await openCard("fr", { current: "v1.0.0", self_update: false, self_update_reason: "binary directory not writable by this user" });
      expect(hint(card).textContent).toContain("(binary directory not writable by this user)");
    });

    it("says the platform is unsupported when the server gives no reason at all", async () => {
      const card = await openCard("fr", { current: "v1.0.0", self_update: false });
      expect(hint(card).textContent).toContain(`(${translations.fr["settings.updateReasonUnknown"]})`);
    });
  });
});
