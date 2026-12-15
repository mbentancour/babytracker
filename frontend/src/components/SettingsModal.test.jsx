import { describe, it, expect, afterEach, beforeAll, afterAll, vi } from "vitest";
import { render, screen, cleanup, fireEvent } from "@testing-library/react";
import { I18nProvider, AVAILABLE_LANGUAGES, translations } from "../utils/i18n";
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

describe("updating BabyTracker from Settings → Server", () => {
  const ENGLISH = "Apply the update? BabyTracker will restart and the page will briefly be unavailable.";

  afterEach(() => {
    for (const name of Object.keys(answers)) delete answers[name];
    localStorage.clear();
    vi.unstubAllGlobals();
  });

  // An installation that can update itself, with a newer version out. Opens
  // Settings in `locale`, finds the update and presses its button; `answer` is
  // what the person says to the question that follows. The card's buttons are
  // looked up in English because they are English in every language: only its
  // question is translated.
  async function pressUpdate(locale, answer) {
    localStorage.setItem("babytracker_locale", locale);
    answers.getVersion = () => Promise.resolve({ current: "v1.0.0", self_update: true });
    answers.checkUpdate = () => Promise.resolve({ current: "v1.0.0", latest: "v9.9.9", update_available: true });
    // The server never answers here: a finished update sets a timer that
    // reloads the page five seconds later, and a test should leave none behind.
    const applyUpdate = (answers.applyUpdate = vi.fn(() => new Promise(() => {})));
    const ask = vi.fn(() => answer);
    vi.stubGlobal("confirm", ask);
    render(
      <I18nProvider>
        <PreferencesProvider>
          <SettingsModal isAdmin unitSystem="metric" children={[]} onClose={() => {}} />
        </PreferencesProvider>
      </I18nProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: translations[locale]["settings.server"] }));
    fireEvent.click(await screen.findByRole("button", { name: "Check for updates" }));
    fireEvent.click(await screen.findByRole("button", { name: "Update to v9.9.9" }));
    return { ask, applyUpdate };
  }

  it.each(AVAILABLE_LANGUAGES.map(({ code }) => [code]))("%s: asks first, in the picked language", async (code) => {
    const { ask, applyUpdate } = await pressUpdate(code, false);
    expect(ask).toHaveBeenCalledTimes(1);
    expect(ask).toHaveBeenCalledWith(translations[code]["settings.updateConfirm"]);
    if (code === "en") expect(ask).toHaveBeenCalledWith(ENGLISH);
    else expect(ask).not.toHaveBeenCalledWith(ENGLISH);
    expect(applyUpdate).not.toHaveBeenCalled();
  });

  it("updates to the version it found on a yes", async () => {
    const { applyUpdate } = await pressUpdate("fr", true);
    expect(applyUpdate).toHaveBeenCalledTimes(1);
    expect(applyUpdate).toHaveBeenCalledWith("v9.9.9");
    expect(screen.getByRole("button", { name: "Applying..." }).disabled).toBe(true);
  });

  it("changes nothing on a no", async () => {
    const { applyUpdate } = await pressUpdate("fr", false);
    expect(applyUpdate).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Update to v9.9.9" }).disabled).toBe(false);
  });
});
