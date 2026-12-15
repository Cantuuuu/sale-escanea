const saleOrigin = document.body.dataset.saleOrigin;

const zxingFormats = {
  ean_13: () => ZXing.BarcodeFormat.EAN_13,
  ean_8: () => ZXing.BarcodeFormat.EAN_8,
  upc_a: () => ZXing.BarcodeFormat.UPC_A,
  qr_code: () => ZXing.BarcodeFormat.QR_CODE,
};

function isCameraAnswer(event) {
  return (
    event.source === parent &&
    event.origin === saleOrigin &&
    event.data?.type === "sale:camera" &&
    typeof event.data.allowed === "boolean"
  );
}

export function askCamera() {
  return new Promise((resolve) => {
    const listener = (event) => {
      if (!isCameraAnswer(event)) return;
      window.removeEventListener("message", listener);
      resolve(event.data.allowed);
    };
    window.addEventListener("message", listener);
    parent.postMessage({ type: "sale:camera" }, saleOrigin);
  });
}

export function onCameraAnswer(callback) {
  const listener = (event) => {
    if (isCameraAnswer(event)) callback(event.data.allowed);
  };
  window.addEventListener("message", listener);
  return () => window.removeEventListener("message", listener);
}

export async function startScanner(video, { formats, onCode, onProblem }) {
  let stream;
  let reader;
  let stopped = false;
  let scanTimer;
  let lastCode = "";
  let lastSeenAt = 0;

  function stop() {
    if (stopped) return;
    stopped = true;
    clearTimeout(scanTimer);
    reader?.reset();
    stream?.getTracks().forEach((track) => {
      track.stop();
    });
    video.pause();
    video.srcObject = null;
    window.removeEventListener("pagehide", stop);
  }

  function reportCode(code) {
    if (stopped || !code) return;
    const now = Date.now();
    const heldCode = code === lastCode && now - lastSeenAt <= 1500;
    lastCode = code;
    lastSeenAt = now;
    if (heldCode) return;
    navigator.vibrate?.(60);
    onCode(code);
  }

  try {
    stream = await navigator.mediaDevices.getUserMedia({
      video: { facingMode: { ideal: "environment" } },
      audio: false,
    });
    video.srcObject = stream;
    window.addEventListener("pagehide", stop, { once: true });

    const Detector = globalThis.BarcodeDetector;
    if (Detector && typeof Detector.getSupportedFormats === "function") {
      const supported = await Detector.getSupportedFormats().catch(() => []);
      const supportedRequestedFormats = formats.filter((format) => supported.includes(format));
      if (supported.includes("ean_13") && supportedRequestedFormats.length === formats.length) {
        let detector;
        try {
          detector = new Detector({ formats: supportedRequestedFormats });
        } catch {
          detector = null;
        }
        if (!detector) return startZXing();
        await video.play();
        const scan = async () => {
          if (stopped) return;
          try {
            for (const result of await detector.detect(video)) reportCode(result.rawValue);
          } catch {
            if (!stopped) scanTimer = setTimeout(scan, 100);
            return;
          }
          if (!stopped) scanTimer = setTimeout(scan, 100);
        };
        void scan();
        return stop;
      }
    }

    return startZXing();
  } catch {
    stop();
    onProblem("No pudimos abrir la cámara. Escribe el código.");
    return () => {};
  }

  function startZXing() {
    const hints = new Map([
      [ZXing.DecodeHintType.POSSIBLE_FORMATS, formats.map((format) => zxingFormats[format]())],
    ]);
    reader = new ZXing.BrowserMultiFormatReader(hints);
    void reader
      .decodeFromVideoElementContinuously(video, (result) => {
        if (result) reportCode(result.getText());
      })
      .catch(() => {
        if (stopped) return;
        stop();
        onProblem("No pudimos abrir la cámara. Escribe el código.");
      });
    return stop;
  }
}
