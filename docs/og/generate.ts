// Rasterize the social card: docs/og/card.svg -> docs/public/assets/og.png.
// Run from docs/: pnpm og
//
// resvg renders with the bundled JetBrains Mono files, so text metrics are
// deterministic — the same font the site serves, on every machine. The PNG is
// committed; neither CI nor consumers need these dev dependencies.
import { Resvg } from "@resvg/resvg-js";
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const svg = readFileSync(join(here, "card.svg"), "utf8");

const resvg = new Resvg(svg, {
  fitTo: { mode: "width", value: 1200 },
  font: {
    fontFiles: [
      join(here, "fonts", "JetBrainsMono-Regular.ttf"),
      join(here, "fonts", "JetBrainsMono-Bold.ttf"),
    ],
    loadSystemFonts: true, // the sans lines still use Helvetica/Arial
    defaultFontFamily: "JetBrains Mono",
  },
});

const out = join(here, "..", "public", "assets", "og.png");
writeFileSync(out, resvg.render().asPng());
console.log("wrote", out);
