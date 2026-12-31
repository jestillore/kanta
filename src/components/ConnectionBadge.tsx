import { useTranslation } from "react-i18next";
import type { Connection } from "@/lib/live";
import { cn } from "@/lib/utils";

const dot: Record<Connection, string> = {
  connecting: "bg-haze",
  live: "bg-teal",
  polling: "bg-teal",
  offline: "bg-destructive",
};

/** Shows how this screen gets queue updates. Text, not only colour, says it. */
export function ConnectionBadge({ connection, className }: { connection: Connection; className?: string }) {
  const { t } = useTranslation();
  return (
    <span role="status" className={cn("inline-flex items-center gap-2 text-sm text-haze", className)}>
      <span aria-hidden className={cn("size-2 rounded-full", dot[connection], connection === "connecting" && "animate-pulse")} />
      {t(`connection.${connection}`)}
    </span>
  );
}
