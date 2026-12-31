import { QrCode } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { ScanDialog, canScan } from "@/components/ScanDialog";
import { Wordmark } from "@/components/Wordmark";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, ApiError, normalizeCode } from "@/lib/api";
import { setPlayerToken } from "@/lib/identity";

export default function Home() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [code, setCode] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);
  const [joining, setJoining] = useState(false);
  const [scanning, setScanning] = useState(false);

  const start = async () => {
    setStarting(true);
    setError(null);
    try {
      const created = await api.createSession();
      setPlayerToken(created.code, created.playerToken);
      navigate(`/play/${created.code}`);
    } catch {
      setError(t("home.startFailed"));
      setStarting(false);
    }
  };

  const join = async (raw: string) => {
    const c = normalizeCode(raw);
    if (!c) return;
    setJoining(true);
    setError(null);
    try {
      await api.session(c);
      navigate(`/join/${c}`);
    } catch (e) {
      setError(e instanceof ApiError && e.status === 404 ? t("home.noSession", { code: c }) : t("home.startFailed"));
      setJoining(false);
    }
  };

  return (
    <main className="mx-auto flex min-h-dvh max-w-5xl flex-col px-6 py-10 sm:py-16">
      <header>
        <h1>
          <Wordmark className="text-7xl sm:text-9xl" />
        </h1>
        <p className="mt-5 max-w-[32ch] text-lg text-haze sm:text-xl">{t("home.tagline")}</p>
      </header>

      <div className="mt-12 grid flex-1 content-start gap-6 md:grid-cols-[1.1fr_1fr] md:gap-10">
        {/* Joining comes first on phones, which is where most people land. */}
        <section aria-labelledby="join-title" className="rounded-2xl bg-curtain p-6 sm:p-8 md:order-2">
          <h2 id="join-title" className="font-display text-2xl font-bold">
            {t("home.joinTitle")}
          </h2>
          <form
            className="mt-6"
            onSubmit={(e) => {
              e.preventDefault();
              join(code);
            }}
          >
            <Label htmlFor="code" className="text-haze">
              {t("home.codeLabel")}
            </Label>
            <div className="mt-2 flex gap-3">
              <Input
                id="code"
                value={code}
                onChange={(e) => setCode(e.target.value.toUpperCase())}
                placeholder={t("home.codePlaceholder")}
                autoComplete="off"
                autoCapitalize="characters"
                spellCheck={false}
                maxLength={8}
                className="h-14 font-display text-2xl font-bold tracking-[0.2em] text-teal placeholder:text-haze/40"
              />
              <Button type="submit" size="lg" className="h-14 px-6 text-base" disabled={joining || normalizeCode(code).length < 6}>
                {t("home.join")}
              </Button>
            </div>
          </form>
          {canScan() && (
            <Button variant="secondary" size="lg" className="mt-4 h-12 w-full text-base" onClick={() => setScanning(true)}>
              <QrCode aria-hidden />
              {t("home.scan")}
            </Button>
          )}
        </section>

        <section aria-labelledby="start-title" className="flex flex-col justify-between gap-6 rounded-2xl border border-border p-6 sm:p-8 md:order-1">
          <div>
            <h2 id="start-title" className="font-display text-2xl font-bold">
              {t("home.startTitle")}
            </h2>
            <p className="mt-2 text-haze">{t("home.startHint")}</p>
          </div>
          <Button size="lg" className="h-14 text-lg font-bold" onClick={start} disabled={starting}>
            {starting ? t("home.starting") : t("home.start")}
          </Button>
        </section>
      </div>

      {error && (
        <p role="alert" className="mt-6 text-destructive">
          {error}
        </p>
      )}

      <footer className="mt-12 text-sm text-haze">{t("home.credit")}</footer>

      <ScanDialog open={scanning} onOpenChange={setScanning} onCode={(c) => { setScanning(false); join(c); }} />
    </main>
  );
}
