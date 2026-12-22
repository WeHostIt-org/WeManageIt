// LoadedImage is a thumbnail or preview that says what it is doing: a
// placeholder while it loads, a fallback when it fails. Retry belongs to the
// page, since the image often sits inside a button (useImageLoad gives it).
import { useState, type ImgHTMLAttributes } from "react";
import { ImageOff } from "lucide-react";
import { Skeleton } from "./Skeleton";

export type ImageState = "loading" | "loaded" | "failed";

export type ImageLoad = {
  src: string;
  state: ImageState;
  settle: (src: string, state: ImageState) => void;
  retry: () => void;
};

/** retrySource asks for src again: a new address, so the browser does not
 * answer with the failure it remembers. */
export const retrySource = (src: string, tries: number) =>
  tries ? `${src}${src.includes("?") ? "&" : "?"}retry=${tries}` : src;

/** useImageLoad follows the loading of one image; a new src starts over. */
export function useImageLoad(src: string): ImageLoad {
  const [at, setAt] = useState<{
    of: string;
    tries: number;
    state: ImageState;
  }>({ of: src, tries: 0, state: "loading" });
  const now =
    at.of === src ? at : { of: src, tries: 0, state: "loading" as const };
  const shown = retrySource(src, now.tries);
  return {
    src: shown,
    state: now.state,
    // An event of the image before this one is not this one's.
    settle: (from, state) => from === shown && setAt({ ...now, state }),
    retry: () => setAt({ of: src, tries: now.tries + 1, state: "loading" }),
  };
}

export function LoadedImage({
  image,
  alt,
  className,
  ...rest
}: { image: ImageLoad; alt: string } & Omit<
  ImgHTMLAttributes<HTMLImageElement>,
  "src" | "onLoad" | "onError"
>) {
  return (
    <span className="loaded-image">
      <img
        key={image.src}
        {...rest}
        className={className}
        src={image.src}
        alt={image.state === "failed" ? "" : alt}
        data-state={image.state}
        onLoad={() => image.settle(image.src, "loaded")}
        onError={() => image.settle(image.src, "failed")}
      />
      {image.state === "loading" && <Skeleton />}
      {image.state === "failed" && (
        <span className="image-failed">
          <ImageOff size={20} aria-hidden="true" />
          Image Not Loaded
        </span>
      )}
    </span>
  );
}
