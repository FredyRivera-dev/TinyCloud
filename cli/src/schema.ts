import * as z from "zod";

export const CONFIG_FILENAME = "tinycloud.json";
export const CONFIG_VERSION = 1 as const;

export const TinyCloudConfigSchema = z.strictObject({
  version: z.literal(CONFIG_VERSION).default(CONFIG_VERSION),
});

export type TinyCloudConfig = z.infer<typeof TinyCloudConfigSchema>;