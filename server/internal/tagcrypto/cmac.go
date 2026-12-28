// SPDX-License-Identifier: AGPL-3.0-or-later

package tagcrypto

import (
	"crypto/aes"
	"crypto/subtle"
)

// cmac returns the AES-CMAC of msg, as defined in RFC 4493.
func cmac(key [16]byte, msg []byte) [16]byte {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		panic("tagcrypto: AES refused a 16-byte key")
	}
	var x [aes.BlockSize]byte
	for len(msg) > aes.BlockSize {
		subtle.XORBytes(x[:], x[:], msg[:aes.BlockSize])
		block.Encrypt(x[:], x[:])
		msg = msg[aes.BlockSize:]
	}

	// The last block is masked with one subkey if it is full, and is padded and
	// masked with the other if it is not.
	var subkey, last [aes.BlockSize]byte
	block.Encrypt(subkey[:], subkey[:])
	subkey = double(subkey)
	if n := copy(last[:], msg); n < aes.BlockSize {
		last[n] = 0x80
		subkey = double(subkey)
	}
	subtle.XORBytes(x[:], x[:], last[:])
	subtle.XORBytes(x[:], x[:], subkey[:])
	block.Encrypt(x[:], x[:])
	return x
}

// double multiplies b by x in GF(2^128), without branching on its secret bits.
func double(b [aes.BlockSize]byte) [aes.BlockSize]byte {
	carry := b[0] >> 7
	for i := range len(b) - 1 {
		b[i] = b[i]<<1 | b[i+1]>>7
	}
	b[len(b)-1] = b[len(b)-1]<<1 ^ carry*0x87
	return b
}
