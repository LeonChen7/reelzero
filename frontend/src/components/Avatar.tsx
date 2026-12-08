// Round avatar: the user's photo, or the first letter of their name.
export function Avatar({ name, url, size = 40, ring = false }: { name?: string; url?: string; size?: number; ring?: boolean }) {
  const letter = (name ?? "?").slice(0, 1).toUpperCase();
  const hue = [...(name ?? "")].reduce((a, c) => a + c.charCodeAt(0), 0) % 360;
  return (
    <span
      className={`inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full font-bold ${ring ? "border-2 border-text" : ""}`}
      style={{ width: size, height: size, fontSize: size * 0.42, background: url ? undefined : `hsl(${hue} 35% 28%)` }}
    >
      {url ? <img src={url} alt="" className="h-full w-full object-cover" /> : letter}
    </span>
  );
}
