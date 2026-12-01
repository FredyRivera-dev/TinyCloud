import * as z from "zod";
import { BYTE_SIZE_PATTERN } from "./size.js";

export const CONFIG_FILENAME = "tinycloud.json";
export const CONFIG_VERSION = 2 as const;
export const LEGACY_CONFIG_VERSION = 1 as const;
export const DEFAULT_COMPOSE_FILE = "docker-compose.yml";

// PostgreSQL is the primary target. The other engines are accepted for
// compatibility with existing compose stacks.
export const DATABASE_ENGINES = [
  "postgres",
  "mysql",
  "mariadb",
  "mongodb",
  "valkey",
  "redis",
] as const;
export type DatabaseEngine = (typeof DATABASE_ENGINES)[number];

const COMPOSE_NAME_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/;

export const ServiceNameSchema = z
  .string()
  .regex(COMPOSE_NAME_PATTERN, "service name: letters, digits, '_', '.', '-'");

export const VolumeNameSchema = z
  .string()
  .regex(COMPOSE_NAME_PATTERN, "volume name: letters, digits, '_', '.', '-'");

export const DomainSchema = z
  .string()
  .regex(
    /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/,
    "invalid lowercase domain",
  );

export const PortSchema = z.number().int().min(1).max(65535);

export const ByteSizeSchema = z
  .string()
  .regex(BYTE_SIZE_PATTERN, "size must look like 512MiB or 1GiB")
  .refine((value) => Number.parseFloat(value) > 0, "size must be greater than zero");

export const ResourcesSchema = z
  .strictObject({
    cpu: z.number().finite().positive().optional(),
    memory: ByteSizeSchema.optional(),
    storage: ByteSizeSchema.optional(),
  })
  .refine((resources) => Object.keys(resources).length > 0, {
    message: "resources must set at least one of cpu, memory or storage",
  });

export const VolumePolicySchema = z.strictObject({
  size: ByteSizeSchema,
  backup: z.boolean().optional(),
});

export const VolumesSchema = z
  .record(VolumeNameSchema, VolumePolicySchema)
  .refine((volumes) => Object.keys(volumes).length > 0, {
    message: "volumes must set at least one volume",
  });

export const ExposeSchema = z.strictObject({
  domain: DomainSchema,
  port: PortSchema,
});

export const AppServiceSchema = z.strictObject({
  type: z.literal("app"),
  // Optional in the input. Parsing normalizes a missing expose to [].
  expose: z.array(ExposeSchema).default([]),
  resources: ResourcesSchema.optional(),
  volumes: VolumesSchema.optional(),
});

export const DatabaseServiceSchema = z.strictObject({
  type: z.literal("database"),
  engine: z.enum(DATABASE_ENGINES),
  resources: ResourcesSchema.optional(),
  volumes: VolumesSchema.optional(),
});

export const ServiceSchema = z.discriminatedUnion("type", [
  AppServiceSchema,
  DatabaseServiceSchema,
]);

export const ConfigVersionSchema = z.union([
  z.literal(LEGACY_CONFIG_VERSION),
  z.literal(CONFIG_VERSION),
]);

export const TinyCloudConfigSchema = z
  .strictObject({
    $schema: z.string().optional(),
    version: ConfigVersionSchema.default(CONFIG_VERSION),
    compose: z.string().min(1).default(DEFAULT_COMPOSE_FILE),
    services: z.record(ServiceNameSchema, ServiceSchema).default({}),
  })
  .superRefine((config, ctx) => {
    if (config.version === LEGACY_CONFIG_VERSION) {
      for (const [name, service] of Object.entries(config.services)) {
        for (const field of ["resources", "volumes"] as const) {
          if (service[field] !== undefined) {
            ctx.addIssue({
              code: "custom",
              path: ["services", name, field],
              message: `${field} requires version ${CONFIG_VERSION}`,
            });
          }
        }
      }
    }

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
export type ResourcesConfig = z.infer<typeof ResourcesSchema>;
export type VolumePolicy = z.infer<typeof VolumePolicySchema>;
export type VolumesConfig = z.infer<typeof VolumesSchema>;
