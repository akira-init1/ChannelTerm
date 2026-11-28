import { randomUUID } from "node:crypto";

export const credentialScheme = "channelterm-credential";

/** A reveal publishes an image only. The workbench receives an opaque URL, with no raw credential. */
export class AgentCredentialImages {
  private readonly images = new Map<
    number,
    { id: string; token: string; valid: () => boolean; expires: number }
  >();

  reveal(owner: number, token: string, valid: () => boolean) {
    const id = randomUUID();
    this.images.set(owner, { id, token, valid, expires: Date.now() + 60_000 });
    return `${credentialScheme}://view/${id}`;
  }

  hide(owner: number) {
    this.images.delete(owner);
  }

  response(request: Request) {
    const url = new URL(request.url);
    // Chromium can omit fetch metadata on custom schemes. Fetch support and
    // CORS stay disabled for this scheme, so an image load is the only renderer access.
    const destination = request.headers.get("sec-fetch-dest");
    const imageRequest =
      destination === "image" ||
      (!destination && request.headers.get("accept")?.startsWith("image/"));
    if (
      request.method !== "GET" ||
      !imageRequest ||
      url.protocol !== credentialScheme + ":" ||
      url.host !== "view" ||
      url.search
    )
      return new Response(null, { status: 403 });

    for (const [owner, image] of this.images) {
      if (image.expires <= Date.now() || !image.valid()) {
        this.hide(owner);
        continue;
      }
      if (url.pathname !== `/${image.id}`) continue;
      // Consume the grant on the first image load, including after a page reload.
      this.hide(owner);
      const lines = Array.from(image.token).reduce<string[]>(
        (rows, character, index) => {
          if (index % 46 === 0) rows.push("");
          rows[rows.length - 1] += character;
          return rows;
        },
        [],
      );
      const escape = (value: string) =>
        value
          .replaceAll("&", "&amp;")
          .replaceAll("<", "&lt;")
          .replaceAll(">", "&gt;");
      const text = lines
        .map(
          (line, index) =>
            `<text x="10" y="${19 + index * 20}">${escape(line)}</text>`,
        )
        .join("");
      return new Response(
        `<svg xmlns="http://www.w3.org/2000/svg" width="470" height="${lines.length * 20 + 9}"><rect width="100%" height="100%" rx="5" fill="#171c24"/><g font-family="monospace" font-size="16" fill="#f1f4fa">${text}</g></svg>`,
        {
          headers: {
            "Content-Type": "image/svg+xml",
            "Cache-Control": "no-store",
            "X-Content-Type-Options": "nosniff",
            "Content-Security-Policy": "default-src 'none'",
          },
        },
      );
    }
    return new Response(null, { status: 404 });
  }
}
