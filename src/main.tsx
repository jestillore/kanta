import { StrictMode, Suspense, lazy } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Route, Routes } from "react-router";
import { Toaster } from "@/components/ui/sonner";
import Home from "@/pages/Home";
import "./i18n";
import "./index.css";

// The player carries the synthesiser; phones only ever load the remote.
const Player = lazy(() => import("@/pages/Player"));
const Remote = lazy(() => import("@/pages/Remote"));
const Admin = lazy(() => import("@/pages/Admin"));

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserRouter>
      <Suspense fallback={<main className="min-h-dvh" aria-busy />}>
      <Routes>
        <Route path="/" element={<Home />} />
        <Route path="/play/:code" element={<Player />} />
        <Route path="/join/:code" element={<Remote />} />
        <Route path="/admin" element={<Admin />} />
        <Route path="*" element={<Home />} />
      </Routes>
      </Suspense>
    </BrowserRouter>
    <Toaster position="top-center" />
  </StrictMode>,
);
