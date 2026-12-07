import Image from "next/image";
import { Avatar, Style } from "@dicebear/core";
import glass from "@dicebear/styles/glass.json" with { type: "json" };

const style = new Style(glass);
const cache = new Map<string, string>();

function avatarSource(seed: string) {
  const key = seed || "project";
  const cached = cache.get(key);
  if (cached) return cached;

  const src = new Avatar(style, {
    seed: key,
    size: 72,
    animation: false,
  }).toDataUri();
  cache.set(key, src);
  return src;
}

type Props = {
  seed: string;
  size?: number;
};

// Avatar determinista del proyecto (DiceBear Glass), generado en local.
export function ProjectAvatar({ seed, size = 36 }: Props) {
  return (
    <Image
      src={avatarSource(seed)}
      alt=""
      aria-hidden
      width={size}
      height={size}
      unoptimized
      className="shrink-0 rounded-lg border border-border"
      style={{ width: size, height: size }}
    />
  );
}
