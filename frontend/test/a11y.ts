import axe from "axe-core";
import { expect } from "vitest";

/**
 * Runs axe-core on a rendered container and fails with a readable list of
 * violations. jsdom has no layout, so colour-contrast and other visual rules are
 * disabled here: this catches structural problems (labels, roles, names, ids),
 * not everything. Manual testing with assistive technology is still required.
 */
export async function expectNoA11yViolations(container: HTMLElement) {
  const results = await axe.run(container, {
    rules: { "color-contrast": { enabled: false }, region: { enabled: false } },
  });
  const summary = results.violations.map((v) => `${v.id}: ${v.help} (${v.nodes.map((n) => n.target.join(" ")).join(", ")})`);
  expect(summary, summary.join("\n")).toEqual([]);
}
