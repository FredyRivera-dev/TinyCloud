import * as z from "zod";
import {
  CONFIG_FILENAME,
  DATABASE_ENGINES,
  DEFAULT_COMPOSE_FILE,
  TinyCloudConfigSchema,
} from "./schema.js";

export const DOC_FORMATS = ["text", "json-schema", "example"] as const;
export type DocFormat = (typeof DOC_FORMATS)[number];

function buildExample() {
  return TinyCloudConfigSchema.parse({
    version: 1,
    compose: DEFAULT_COMPOSE_FILE,
    services: {
      web: { type: "app", expose: [{ domain: "app.example.com", port: 3000 }] },
      db: { type: "database", engine: "postgres" },
    },
  });
}

function textDoc(): string {
  const example = JSON.stringify(buildExample(), null, 2);
  return `${CONFIG_FILENAME} REFERENCE

PURPOSE
  ${CONFIG_FILENAME} lives at the repository root next to a Docker Compose file.
  It tells TinyCloud which compose services are web apps to expose on a domain
  and which ones are databases.

TOP-LEVEL FIELDS
  version   number, must be 1. Optional, defaults to 1.
  compose   string, path to the compose file. Default "${DEFAULT_COMPOSE_FILE}".
  services  object. Keys are compose service names. Default {}.
  $schema   string, optional, only for editor autocompletion.

  Unknown keys are rejected at every level.

SERVICE TYPES
  app
    type    "app"
    expose  array of { domain, port }. Default [].
      domain  lowercase hostname, for example app.example.com
      port    integer 1-65535, the port the container listens on

  database
    type    "database"
    engine  one of: ${DATABASE_ENGINES.join(", ")}

RULES ENFORCED BY THE SCHEMA
  - Service keys use letters, digits, "_", "." and "-", and start with a
    letter or digit.
  - A domain can appear only once per file.
  - Domains are lowercase.

NOT ENFORCED BY THE SCHEMA (TinyCloud may reject these elsewhere)
  - Each service key must match a service name in the compose file.
  - Each domain must belong to a zone linked in TinyCloud.
  - Subdomains are a single label, and api, www, mail, smtp, imap, pop, ftp
    and admin are reserved.
  - A domain must be unique across all projects, not only inside one file.
  - The compose path must stay inside the repository.
  - Credentials never go in this file.

EXAMPLE
${example}

HOW TO WRITE ONE
  1. Read the compose file and list its services.
  2. For each service pick: app, database (supported engines only) or leave
     it out.
  3. For apps that need a public URL add one { domain, port } per domain.
     Use the container port, not the published host port.
  4. Check the result against: tinycloud docs --format json-schema

COMMANDS
  tinycloud init [dir]                 interactive wizard
  tinycloud init [dir] --yes           minimal file, no prompts
  tinycloud docs                       this text
  tinycloud docs --format example      valid example only
  tinycloud docs --format json-schema  JSON Schema (draft 2020-12). It does
                                       not include the duplicate-domain rule.
`;
}

export function renderDocs(format: DocFormat): string {
  switch (format) {
    case "text":
      return textDoc();
    case "example":
      return JSON.stringify(buildExample(), null, 2) + "\n";
    case "json-schema":
      return (
        JSON.stringify(z.toJSONSchema(TinyCloudConfigSchema, { io: "input" }), null, 2) + "\n"
      );
  }
}