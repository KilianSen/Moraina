// @vitest-environment happy-dom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { State } from "../../bindings/moraina/internal/update/models";
import type { UpdateInfo } from "../lib/updates";

vi.mock("../lib/api", () => ({ Updates: {}, UpdateStatus: "update" }));
vi.mock("@wailsio/runtime", () => ({ Events: { On: () => () => undefined } }));

import { UpdateBadge, UpdateBanner } from "./UpdateBanner";

afterEach(cleanup);

const status = (state: State, over: Partial<UpdateInfo> = {}) =>
  ({ state, latest: "1.2.0", skipped: false, canInstall: true, ...over }) as UpdateInfo;

describe("UpdateBadge", () => {
  it("marks the Settings button while a version is available or ready", () => {
    render(<UpdateBadge status={status(State.StateReady)} />);
    expect(screen.getByTestId("update-badge").getAttribute("title")).toMatch(/1\.2\.0 is ready/);
  });

  it("shows nothing when there is nothing new", () => {
    render(<UpdateBadge status={status(State.StateUpToDate, { latest: "" })} />);
    expect(screen.queryByTestId("update-badge")).toBeNull();
  });
});

describe("UpdateBanner", () => {
  it("leaves an available version to the badge when badged", () => {
    render(<UpdateBanner status={status(State.StateAvailable)} activeGeneration={0} badged />);
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("still shows a failed update when badged", () => {
    render(
      <UpdateBanner status={status(State.StateError, { error: "checksum mismatch" })} activeGeneration={0} badged />,
    );
    expect(screen.getByRole("status").textContent).toMatch(/checksum mismatch/);
  });

  it("announces an available version itself when not badged", () => {
    render(<UpdateBanner status={status(State.StateAvailable)} activeGeneration={0} />);
    expect(screen.getByRole("status").textContent).toMatch(/1\.2\.0 is available/);
  });
});
