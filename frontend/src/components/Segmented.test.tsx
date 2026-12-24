// @vitest-environment happy-dom
import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Segmented } from "./Segmented";

afterEach(cleanup);

function Range({ start = 7 }: { start?: number }) {
  const [days, setDays] = useState(start);
  return (
    <Segmented
      label="Time range"
      value={days}
      options={[
        [1, "24 hours"],
        [7, "7 days"],
        [30, "30 days"],
      ]}
      onChange={setDays}
    />
  );
}

const radio = (name: string) => screen.getByRole("radio", { name });

describe("Segmented", () => {
  it("is one Tab stop: the chosen option", () => {
    render(<Range />);
    expect(radio("7 days").tabIndex).toBe(0);
    expect(radio("24 hours").tabIndex).toBe(-1);
    expect(radio("30 days").tabIndex).toBe(-1);
  });

  it("chooses with the arrow keys, wrapping, and Home/End, moving focus along", () => {
    render(<Range />);
    radio("7 days").focus();
    fireEvent.keyDown(radio("7 days"), { key: "ArrowRight" });
    expect(radio("30 days").getAttribute("aria-checked")).toBe("true");
    expect(document.activeElement).toBe(radio("30 days"));
    fireEvent.keyDown(radio("30 days"), { key: "ArrowRight" });
    expect(radio("24 hours").getAttribute("aria-checked")).toBe("true");
    fireEvent.keyDown(radio("24 hours"), { key: "ArrowUp" });
    expect(radio("30 days").getAttribute("aria-checked")).toBe("true");
    fireEvent.keyDown(radio("30 days"), { key: "Home" });
    expect(document.activeElement).toBe(radio("24 hours"));
    fireEvent.keyDown(radio("24 hours"), { key: "End" });
    expect(radio("30 days").tabIndex).toBe(0);
  });

  it("keeps a Tab stop when no option is chosen", () => {
    render(<Range start={99} />);
    expect(radio("24 hours").tabIndex).toBe(0);
  });

  it("skips an unavailable option with the arrow keys and cannot choose it", () => {
    function Panes() {
      const [pane, setPane] = useState("a");
      return (
        <Segmented
          label="Details"
          value={pane}
          options={[
            ["a", "A"],
            ["b", "B", "Not yet", true],
            ["c", "C"],
          ]}
          onChange={setPane}
        />
      );
    }
    render(<Panes />);
    const b = radio("B") as HTMLButtonElement;
    expect(b.disabled).toBe(true);
    fireEvent.click(b);
    expect(radio("A").getAttribute("aria-checked")).toBe("true");
    radio("A").focus();
    fireEvent.keyDown(radio("A"), { key: "ArrowRight" });
    expect(radio("C").getAttribute("aria-checked")).toBe("true");
    expect(document.activeElement).toBe(radio("C"));
    fireEvent.keyDown(radio("C"), { key: "ArrowLeft" });
    expect(document.activeElement).toBe(radio("A"));
  });
});
