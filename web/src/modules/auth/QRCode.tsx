import { useEffect, useState } from "react";
import { toDataURL } from "qrcode";

// QRCode draws a value (such as an authenticator's otpauth address) as a
// QR code, in the browser: the value never leaves the page.
export function QRCode({ value, label }: { value: string; label: string }) {
  const [src, setSrc] = useState("");
  useEffect(() => {
    let active = true;
    void toDataURL(value, { errorCorrectionLevel: "M", margin: 2, width: 224 })
      .then((url) => active && setSrc(url))
      .catch(() => active && setSrc(""));
    return () => {
      active = false;
    };
  }, [value]);
  if (!src) return null;
  return (
    <img className="qr-code" src={src} alt={label} width={224} height={224} />
  );
}
