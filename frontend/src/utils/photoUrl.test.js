import { describe, it, expect, afterEach, vi } from "vitest";
import { fullscreenPhotoUrl, photoUrl } from "./photoUrl";

function mockScreen(width, height, dpr = 1) {
  vi.stubGlobal("screen", { width, height });
  vi.stubGlobal("devicePixelRatio", dpr);
}

afterEach(() => vi.unstubAllGlobals());

describe("fullscreenPhotoUrl", () => {
  it("uses the medium preset on small displays", () => {
    mockScreen(800, 480);
    expect(fullscreenPhotoUrl("a.jpg")).toBe("./api/media/photos/a.jpg?size=medium");
  });

  it("uses the large preset on a 1080p display", () => {
    mockScreen(1920, 1080);
    expect(fullscreenPhotoUrl("a.jpg")).toBe("./api/media/photos/a.jpg?size=large");
  });

  it("accounts for devicePixelRatio", () => {
    // 960 CSS px at 2x = 1920 physical → large, not medium.
    mockScreen(960, 600, 2);
    expect(fullscreenPhotoUrl("a.jpg")).toBe("./api/media/photos/a.jpg?size=large");
  });

  it("caps at the largest preset beyond its resolution", () => {
    mockScreen(3840, 2160);
    expect(fullscreenPhotoUrl("a.jpg")).toBe("./api/media/photos/a.jpg?size=large");
  });

  it("caps at the largest preset when the device double-counts pixels", () => {
    // Misreporting webview: physical px in screen.* AND dpr > 1.
    mockScreen(1920, 1080, 1.5);
    expect(fullscreenPhotoUrl("a.jpg")).toBe("./api/media/photos/a.jpg?size=large");
  });

  it("caps at the largest preset when screen info is unavailable", () => {
    vi.stubGlobal("screen", undefined);
    vi.stubGlobal("devicePixelRatio", undefined);
    expect(fullscreenPhotoUrl("a.jpg")).toBe("./api/media/photos/a.jpg?size=large");
  });

  it("honors an explicit quality preference over the screen size", () => {
    mockScreen(3840, 2160);
    expect(fullscreenPhotoUrl("a.jpg", "medium")).toBe("./api/media/photos/a.jpg?size=medium");
    expect(fullscreenPhotoUrl("a.jpg", "large")).toBe("./api/media/photos/a.jpg?size=large");
  });

  it("requests the original when quality is 'original'", () => {
    mockScreen(800, 480);
    expect(fullscreenPhotoUrl("a.jpg", "original")).toBe("./api/media/photos/a.jpg");
  });

  it("treats an unknown quality value as auto", () => {
    mockScreen(1920, 1080);
    expect(fullscreenPhotoUrl("a.jpg", "bogus")).toBe("./api/media/photos/a.jpg?size=large");
  });
});

describe("photoUrl", () => {
  it("builds the URL of the original or of a rendition", () => {
    expect(photoUrl("a.jpg")).toBe("./api/media/photos/a.jpg");
    expect(photoUrl("a.jpg", "thumb")).toBe("./api/media/photos/a.jpg?size=thumb");
  });

  it("escapes the file name", () => {
    expect(photoUrl("my photo (1).jpg", "thumb")).toBe("./api/media/photos/my%20photo%20(1).jpg?size=thumb");
    expect(photoUrl("a#b?c=d&e.jpg")).toBe("./api/media/photos/a%23b%3Fc%3Dd%26e.jpg");
    expect(photoUrl("../../users/")).toBe("./api/media/photos/..%2F..%2Fusers%2F");
    mockScreen(800, 480);
    expect(fullscreenPhotoUrl("x.jpg?size=thumb#")).toBe("./api/media/photos/x.jpg%3Fsize%3Dthumb%23?size=medium");
  });
});
