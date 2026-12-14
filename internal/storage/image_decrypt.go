package storage

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
)

// 黄果短剧（pic.wirqed.cn 等）图片以 AES-128-CBC(PKCS7) 整体加密，前端 JS 解密后再显示；
// 与常见「吃瓜」站模板使用同一组固定 key/iv。
var (
	encryptedImageKey = []byte("f5d965df75336270")
	encryptedImageIV  = []byte("97b60394abc2fbe1")
)

// decryptImageData 还原加密图片；已是正常图片、或解密后不是图片的数据原样返回 false。
func decryptImageData(data []byte) ([]byte, bool) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 || imageExt(data) != "" {
		return data, false
	}
	block, err := aes.NewCipher(encryptedImageKey)
	if err != nil {
		return data, false
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, encryptedImageIV).CryptBlocks(out, data)
	if imageExt(out) == "" {
		return data, false
	}
	if pad := int(out[len(out)-1]); pad > 0 && pad <= aes.BlockSize && bytes.Equal(out[len(out)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		out = out[:len(out)-pad]
	}
	return out, true
}

// imageExt 按文件头识别图片格式，未知格式返回空字符串。
func imageExt(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return ".jpg"
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		return ".png"
	case bytes.HasPrefix(data, []byte("GIF8")):
		return ".gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		return ".webp"
	}
	return ""
}
