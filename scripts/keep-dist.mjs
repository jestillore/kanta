// Restores the placeholder Vite deletes when it empties internal/webui/dist,
// so the go:embed directive always has a file to match.
import { writeFileSync } from "node:fs";

writeFileSync("internal/webui/dist/.gitkeep", "");
