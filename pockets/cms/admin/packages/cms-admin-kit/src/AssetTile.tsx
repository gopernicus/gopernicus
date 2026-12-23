// What one media asset looks like in a grid: a lazy thumbnail for an image,
// a file badge for anything else, and its name. Presentational only: the
// caller wraps it in the button or link that acts on the asset.

import type { Asset } from "@gopernicus/cms-client";

export interface AssetTileProps {
  asset: Asset;
  /** The visible name; default the alt text, else the filename. */
  label?: string;
}

export function AssetTile({ asset, label }: AssetTileProps) {
  const image = asset.content_type.startsWith("image/");
  return (
    <span className="gp-asset__tile">
      {image ? (
        // The tile's name says what it is; the thumbnail adds nothing for a screen reader.
        <img src={asset.url} alt="" width={asset.width || undefined} height={asset.height || undefined} loading="lazy" decoding="async" />
      ) : (
        <span className="gp-asset__file" aria-hidden="true">{fileBadge(asset)}</span>
      )}
      <span className="gp-asset__name">{label ?? (asset.alt || asset.filename)}</span>
    </span>
  );
}

/** "PDF" for report.pdf; the media subtype when the name has no extension. */
function fileBadge(a: Asset): string {
  const dot = a.filename.lastIndexOf(".");
  const ext = dot > 0 ? a.filename.slice(dot + 1) : (a.content_type.split("/")[1] ?? "");
  return (ext || "file").slice(0, 5).toUpperCase();
}
