// Writes docs/integrate.md from src/lib/integration.ts (the single source).
// `--check` fails if the committed file is out of date (used in CI).
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { guideMarkdown } from "../src/lib/integration.ts";

const target = fileURLToPath(new URL("../../docs/integrate.md", import.meta.url));
const header =
  "<!-- Generated from web/src/lib/integration.ts by `npm run docs:gen` in web/. Edit that file, not this one. -->\n\n";
const next = header + guideMarkdown("https://audit.example.com");

if (process.argv.includes("--check")) {
  let current = "";
  try {
    current = readFileSync(target, "utf8");
  } catch {}
  if (current !== next) {
    console.error("docs/integrate.md is out of date. Run `npm run docs:gen` in web/ and commit it.");
    process.exit(1);
  }
  console.log("docs/integrate.md is up to date.");
} else {
  writeFileSync(target, next);
  console.log("wrote docs/integrate.md");
}
