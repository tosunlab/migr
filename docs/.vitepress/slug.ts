// The heading slug GitHub gives a heading (github-slugger's rule), so a link written in docs/ lands on
// its heading both where GitHub renders the file and on the VitePress site (issue #97).

// dropped matches every character a GitHub slug leaves out: all but letters, marks, numbers,
// connector punctuation such as `_`, hyphens and spaces.
const dropped = /[^\p{L}\p{M}\p{N}\p{Pc} -]/gu;

// slugify lowercases a heading's text, drops its punctuation and turns each space into a hyphen.
export function slugify(heading: string): string {
  return heading.toLowerCase().replace(dropped, "").replaceAll(" ", "-");
}
