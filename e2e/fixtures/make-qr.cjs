const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const ZXing = require("../../internal/escanea/screens/vendor/zxing-0.21.3.min.js");
const width = 640;
const height = 480;
const payload = "ESC1:7501000111206*2";
const output = path.join(__dirname, "carrito-qr.y4m");
const temporary = fs.mkdtempSync(path.join(os.tmpdir(), "escanea-qr-"));
const pgm = path.join(temporary, "carrito-qr.pgm");

try {
  const matrix = new ZXing.QRCodeWriter().encode(
    payload,
    ZXing.BarcodeFormat.QR_CODE,
    width,
    height,
    new Map([[ZXing.EncodeHintType.ERROR_CORRECTION, "M"]]),
  );
  const pixels = Buffer.alloc(width * height);
  for (let y = 0; y < height; y += 1) {
    for (let x = 0; x < width; x += 1) {
      pixels[y * width + x] = matrix.get(x, y) ? 0 : 255;
    }
  }
  fs.writeFileSync(pgm, Buffer.concat([Buffer.from(`P5\n${width} ${height}\n255\n`), pixels]));
  execFileSync(
    "ffmpeg",
    [
      "-hide_banner",
      "-loglevel",
      "error",
      "-y",
      "-i",
      pgm,
      "-frames:v",
      "1",
      "-pix_fmt",
      "yuv420p",
      output,
    ],
    { stdio: "inherit" },
  );
} finally {
  fs.rmSync(temporary, { recursive: true, force: true });
}
