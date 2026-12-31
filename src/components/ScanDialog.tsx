import type { IDetectedBarcode } from "@yudiel/react-qr-scanner";
import { Suspense, lazy, useState } from "react";
import { useTranslation } from "react-i18next";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { codeFromScan } from "@/lib/api";

const Scanner = lazy(() => import("@yudiel/react-qr-scanner").then((m) => ({ default: m.Scanner })));

/** The camera needs a secure page; over plain http on the LAN it is hidden. */
export const canScan = () => typeof window !== "undefined" && window.isSecureContext && !!navigator.mediaDevices?.getUserMedia;

export function ScanDialog({ open, onOpenChange, onCode }: { open: boolean; onOpenChange: (open: boolean) => void; onCode: (code: string) => void }) {
  const { t } = useTranslation();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("scan.title")}</DialogTitle>
          <DialogDescription>{t("scan.description")}</DialogDescription>
        </DialogHeader>
        {/* Mounted only while open, so each opening starts scanning afresh. */}
        <Camera onCode={onCode} />
      </DialogContent>
    </Dialog>
  );
}

function Camera({ onCode }: { onCode: (code: string) => void }) {
  const { t } = useTranslation();
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);

  const onScan = (codes: IDetectedBarcode[]) => {
    for (const c of codes) {
      const code = codeFromScan(c.rawValue);
      if (code) {
        setDone(true);
        onCode(code);
        return;
      }
    }
    setError(t("scan.invalid"));
  };

  return (
    <>
      <div className="aspect-square overflow-hidden rounded-xl bg-velvet">
        <Suspense fallback={null}>
          <Scanner
            formats={["qr_code"]}
            onScan={onScan}
            onError={() => setError(t("scan.cameraError"))}
            constraints={{ facingMode: "environment" }}
            sound={false}
            paused={done}
          />
        </Suspense>
      </div>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </>
  );
}
