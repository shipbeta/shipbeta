import { defineCollection } from "astro:content"
import { glob } from "astro/loaders"

// The guides live in the repository's docs folder, so there is only one copy.
export const collections = { guides: defineCollection({ loader: glob({ pattern: "*.md", base: "../docs" }) }) }
