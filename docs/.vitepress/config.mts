// The documentation site (M14-T5): VitePress over docs/ as it stands, so the specification
// tests and the generated lock tables keep reading the files the site publishes.
import fs from "node:fs";
import path from "node:path";
import { createMarkdownRenderer, defineConfig, type SiteConfig } from "vitepress";
import { assertAnchors, headingIds, type Outside } from "./anchors.ts";
import { slugify } from "./slug.ts";

const repository = "https://github.com/tosunlab/migr";

// outbound points a link that leaves docs/ at the repository on GitHub, where the file it names lives.
function outbound(href: string, page: string): string | undefined {
  if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith("#") || href.startsWith("/")) {
    return undefined;
  }

  const [target, hash = ""] = href.split("#");
  const resolved = path.posix.normalize(path.posix.join("docs", path.posix.dirname(page), target));
  if (resolved.startsWith("docs/")) {
    return undefined;
  }

  return `${repository}/blob/main/${resolved}${hash ? `#${hash}` : ""}`;
}

// repositoryFiles answers the heading ids of a Markdown file outside docs/ that a page links to on
// GitHub, rendering it with the site's own slugs, which are GitHub's.
async function repositoryFiles(site: SiteConfig): Promise<Outside> {
  const md = await createMarkdownRenderer(site.srcDir, site.markdown, site.site.base, site.logger);
  const prefix = `${repository}/blob/main/`;
  const rendered = new Map<string, Set<string>>();
  return (url) => {
    const href = url.origin + url.pathname;
    if (!href.startsWith(prefix) || !href.endsWith(".md")) {
      return undefined;
    }

    const file = path.join(site.srcDir, "..", decodeURIComponent(href.slice(prefix.length)));
    if (!rendered.has(file)) {
      rendered.set(file, fs.existsSync(file) ? headingIds(md.render(fs.readFileSync(file, "utf8"))) : new Set());
    }

    return rendered.get(file);
  };
}

// literal reports HTML these pages mean as text: a placeholder such as <version> in prose, which Vue
// would otherwise read as an element never closed. Comments, the lock tables' markers, stay HTML.
function literal(html: string): boolean {
  return !/^\s*(<!--|<br\s*\/?>)/i.test(html);
}

export default defineConfig({
  title: "migr",
  description: "Polyglot, database-agnostic migrations, safe on a live database.",
  base: "/migr/",
  cleanUrls: true,
  lastUpdated: false,
  srcExclude: ["**/node_modules/**"],
  async buildEnd(site) {
    assertAnchors(site.outDir, site.site.base, await repositoryFiles(site));
  },
  markdown: {
    anchor: { slugify },
    config(md) {
      const code = md.renderer.rules.code_inline!;
      md.renderer.rules.code_inline = (tokens, i, options, env, self) =>
        code(tokens, i, options, env, self).replace(/^<code/, "<code v-pre");

      const text = md.renderer.rules.text!;
      md.renderer.rules.text = (tokens, i, options, env, self) =>
        text(tokens, i, options, env, self).replaceAll("{{", "&#123;&#123;");

      md.core.ruler.push("migr-outbound-links", (state) => {
        const page: string = state.env.relativePath ?? "";
        for (const token of state.tokens) {
          if (token.type === "html_block" && literal(token.content)) {
            token.type = "text";
          }

          for (const child of token.children ?? []) {
            if (child.type === "html_inline" && literal(child.content)) {
              child.type = "text";
            }

            if (child.type !== "link_open") {
              continue;
            }

            const rewritten = outbound(child.attrGet("href") ?? "", page);
            if (rewritten !== undefined) {
              child.attrSet("href", rewritten);
            }
          }
        }
      });
    },
  },
  themeConfig: {
    nav: [
      { text: "Guide", link: "/getting-started" },
      { text: "Drivers", link: "/drivers/postgres" },
      { text: "Zero-downtime", link: "/zero-downtime" },
      { text: "Reference", link: "/ir" },
      { text: "Design", link: "/design/" },
    ],
    sidebar: [
      {
        text: "Guide",
        items: [
          { text: "Getting started", link: "/getting-started" },
          { text: "Go", link: "/guides/go" },
          { text: "TypeScript", link: "/guides/typescript" },
          { text: "Python", link: "/guides/python" },
          { text: "SQL", link: "/guides/sql" },
          { text: "Visualizing migrations", link: "/visualizing" },
        ],
      },
      {
        text: "Drivers",
        items: [
          { text: "PostgreSQL", link: "/drivers/postgres" },
          { text: "MySQL and MariaDB", link: "/drivers/mysql" },
          { text: "SQLite", link: "/drivers/sqlite" },
          { text: "Driver plugins", link: "/drivers/plugins" },
        ],
      },
      { text: "Zero-downtime", items: [{ text: "The zero-downtime guide", link: "/zero-downtime" }] },
      {
        text: "Reference",
        items: [
          { text: "Operation IR", link: "/ir" },
          { text: "Runtime protocol", link: "/protocol" },
          { text: "Driver plugin protocol", link: "/driver-protocol" },
        ],
      },
      {
        text: "Design",
        items: [
          { text: "Overview", link: "/design/" },
          { text: "The Operation IR", link: "/design/ir" },
          { text: "The driver contract", link: "/design/drivers" },
          { text: "The lock-impact model", link: "/design/lock-impact" },
          { text: "The run model", link: "/design/runs" },
          { text: "Shadow-table internals", link: "/design/shadow-tables" },
        ],
      },
      { text: "Maintainers", items: [{ text: "Releasing", link: "/releasing" }] },
    ],
    search: { provider: "local" },
    socialLinks: [{ icon: "github", link: repository }],
    editLink: { pattern: `${repository}/edit/main/docs/:path`, text: "Edit this page on GitHub" },
    outline: { level: [2, 3] },
  },
});
