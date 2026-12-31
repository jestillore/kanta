// Copies SpessaSynth's audio worklet into public/, where the browser loads it.
import { copyFileSync, mkdirSync } from "node:fs";

const src = "node_modules/spessasynth_lib/dist/spessasynth_processor.min.js";
mkdirSync("public", { recursive: true });
copyFileSync(src, "public/spessasynth_processor.min.js");
