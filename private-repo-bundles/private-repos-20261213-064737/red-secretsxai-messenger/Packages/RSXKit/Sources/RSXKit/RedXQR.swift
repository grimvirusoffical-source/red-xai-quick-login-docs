import CRsxImage

/// The red-X QR image carrier (JF's docs: "red-X PNG ... sometimes called QR-style conversion").
/// Decode uses librsx's frozen C++ reference decoder (rsxi_decode_image). Encode uses JF's unmodified
/// Python encoder (redsecretsxai._image.encode_image) through an embedded interpreter; the app supplies
/// that via `RedXQREncoding`. The carrier only ever sees ciphertext.
public protocol RedXQREncoding {
    func encodeQR(_ sealed: [UInt8]) throws -> [UInt8]   // returns PNG bytes
}

public enum RedXQR {
    public static let pngSignature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]

    public static func isPNG(_ data: [UInt8]) -> Bool {
        data.count > 8 && Array(data[0..<8]) == pngSignature
    }

    /// PNG -> the sealed bytes it carries. Needs the original lossless PNG (no screenshots/JPEG).
    public static func decode(png: [UInt8]) throws -> [UInt8] {
        guard isPNG(png) else { throw RSXError.imageUnreadable }
        var out: UnsafeMutablePointer<UInt8>? = nil
        var outLen = 0
        let rc = png.withUnsafeBufferPointer { p in rsxi_decode_image(p.baseAddress, p.count, &out, &outLen) }
        guard rc == 0, let ptr = out else {
            if let ptr = out { rsxi_free(ptr) }
            throw rc == 0 ? RSXError.imageUnreadable : RSXError.from(rc)
        }
        let bytes = Array(UnsafeBufferPointer(start: ptr, count: outLen))
        rsxi_free(ptr)
        return bytes
    }
}
