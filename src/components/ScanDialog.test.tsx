import { act, cleanup, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import { ScanDialog } from "./ScanDialog";

// A stand-in for the camera: exposes the paused prop and a way to "scan".
let scan: ((text: string) => void) | null = null;
vi.mock("@yudiel/react-qr-scanner", () => ({
  Scanner: ({ onScan, paused }: { onScan: (codes: { rawValue: string }[]) => void; paused: boolean }) => {
    scan = (text) => onScan([{ rawValue: text }]);
    return <div data-testid="scanner">{paused ? "paused" : "scanning"}</div>;
  },
}));

function Host({ onCode }: { onCode: (c: string) => void }) {
  const [open, setOpen] = useState(true);
  return (
    <>
      <button onClick={() => setOpen(true)}>reopen</button>
      <ScanDialog
        open={open}
        onOpenChange={setOpen}
        onCode={(c) => {
          setOpen(false); // the parent closes it, as Home does
          onCode(c);
        }}
      />
    </>
  );
}

describe("ScanDialog", () => {
  afterEach(cleanup);

  it("scans again after the parent closes and reopens it", async () => {
    const onCode = vi.fn();
    render(<Host onCode={onCode} />);
    expect(await screen.findByText("scanning")).toBeInTheDocument();
    act(() => scan!("http://192.168.1.2:8080/join/K2M9P4"));
    expect(onCode).toHaveBeenCalledWith("K2M9P4");

    act(() => screen.getByText("reopen").click());
    expect(await screen.findByTestId("scanner")).toHaveTextContent("scanning");
  });
});
