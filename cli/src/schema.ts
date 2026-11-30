import * as z from "zod";

export const CONFIG_FILENAME = "tinycloud.json";
export const CONFIG_VERSION = 1 as const;
export const DEFAULT_COMPOSE_FILE = "docker-compose.yml";

export const DATABASE_ENGINES = ["postgres"] as const;
export type DatabaseEngine = (typeof DATABASE_ENGINES)[number];

export const ServiceNameSchema = z
  .string()
  .regex(/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/, "service name: letters, digits, '_', '.', '-'");

export const DomainSchema = z
  .string()
  .regex(
    /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/,
    "invalid lowercase domain",
  );

export const PortSchema = z.number().int().min(1).max(65535);

export const ExposeSchema = z.strictObject({
  domain: DomainSchema,
  port: PortSchema,
});

export const AppServiceSchema = z.strictObject({
  type: z.literal("app"),
  expose: z.array(ExposeSchema).default([]),
});

export const DatabaseServiceSchema = z.strictObject({
  type: z.literal("database"),
  engine: z.enum(DATABASE_ENGINES),
});

export const ServiceSchema = z.discriminatedUnion("type", [
  AppServiceSchema,
  DatabaseServiceSchema,
]);

export const TinyCloudConfigSchema = z
  .strictObject({
    $schema: z.string().optional(),
    version: z.literal(CONFIG_VERSION).default(CONFIG_VERSION),
    compose: z.string().min(1).default(DEFAULT_COMPOSE_FILE),
    services: z.record(ServiceNameSchema, ServiceSchema).default({}),
  })
  .superRefine((config, ctx) => {
    const seen = new Map<string, string>();
    for (const [name, service] of Object.entries(config.services)) {
      if (service.type !== "app") continue;
      service.expose.forEach((e, i) => {
        const owner = seen.get(e.domain);
        if (owner !== undefined) {
          ctx.addIssue({
            code: "custom",
            path: ["services", name, "expose", i, "domain"],
            message: `domain ${e.domain} already used by ${owner}`,
          });
        } else {
          seen.set(e.domain, name);
        }
      });
    }
  });

export type TinyCloudConfig = z.infer<typeof TinyCloudConfigSchema>;
export type ServiceConfig = z.infer<typeof ServiceSchema>;