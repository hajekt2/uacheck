package pdftest

import (
	"bytes"
	"context"
	"fmt"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// EncryptWithRC4Passwords builds a synthetic encrypted fixture with the pinned
// parser library so required-password refusal can be tested. An empty
// userPassword keeps the file readable without a password. These are syntax
// fixtures only: they carry no permission, accessibility or conformance claim.
func EncryptWithRC4Passwords(ctx context.Context, data []byte, userPassword, ownerPassword string) ([]byte, error) {
	conf := model.NewRC4Configuration(userPassword, ownerPassword, 128)
	conf.Permissions = model.PermissionsPrint
	return encryptWith(ctx, data, conf)
}

// EncryptWithAESPasswords is the AES-128 sibling of EncryptWithRC4Passwords: the
// same R4 file, encrypted with the AESV2 crypt filter instead of V2. An empty
// userPassword keeps the file readable without a password. These are syntax
// fixtures only.
func EncryptWithAESPasswords(ctx context.Context, data []byte, userPassword, ownerPassword string) ([]byte, error) {
	conf := model.NewAESConfiguration(userPassword, ownerPassword, 128)
	conf.Permissions = model.PermissionsPrint
	return encryptWith(ctx, data, conf)
}

func encryptWith(ctx context.Context, data []byte, conf *model.Configuration) ([]byte, error) {
	var encrypted bytes.Buffer
	if err := api.Encrypt(ctx, bytes.NewReader(data), &encrypted, conf); err != nil {
		return nil, err
	}
	return encrypted.Bytes(), nil
}

// EncryptPermissions encrypts data with the pdfcpu writer for one revision of the
// standard security handler (2, 3, 4 or 6). The test credentials are synthetic.
// R3 uses the same RC4-128 crypto as the writer's R4 profile, with its legacy
// dictionary shape restored before a fresh serialization and xref generation.
func EncryptPermissions(ctx context.Context, data []byte, revision int, rc4 bool, permissions uint32, mutations ...func(types.Dict)) ([]byte, error) {
	var conf *model.Configuration
	switch revision {
	case 2:
		conf = model.NewRC4Configuration("", "owned-fixture-owner", 40)
	case 3:
		conf = model.NewRC4Configuration("", "owned-fixture-owner", 128)
	case 4:
		conf = model.NewAESConfiguration("", "owned-fixture-owner", 128)
		if rc4 {
			conf = model.NewRC4Configuration("", "owned-fixture-owner", 128)
		}
	case 6:
		conf = model.NewAESConfiguration("", "owned-fixture-owner", 256)
		data = bytes.Replace(data, []byte("%PDF-1.7"), []byte("%PDF-2.0"), 1)
	default:
		return nil, fmt.Errorf("unsupported authored encryption revision")
	}
	conf.Permissions = model.PermissionFlags(permissions)
	var encrypted bytes.Buffer
	if err := api.Encrypt(ctx, bytes.NewReader(data), &encrypted, conf); err != nil {
		return nil, err
	}
	if revision != 2 && revision != 3 && len(mutations) == 0 {
		return encrypted.Bytes(), nil
	}
	conf.Cmd = model.OPTIMIZE
	cpu, err := api.ReadValidateAndOptimize(ctx, bytes.NewReader(encrypted.Bytes()), conf, nil)
	if err != nil {
		return nil, err
	}
	dict, err := cpu.EncryptDict()
	if err != nil {
		return nil, err
	}
	if revision == 2 {
		dict["Length"] = types.Integer(40)
	} else if revision == 3 {
		dict["R"], dict["V"] = types.Integer(3), types.Integer(2)
		for _, key := range []string{"CF", "StmF", "StrF"} {
			delete(dict, key)
		}
		cpu.E.R, cpu.E.V = 3, 2
	}
	for _, mutate := range mutations {
		mutate(dict)
	}
	var out bytes.Buffer
	if err := api.WriteContext(ctx, cpu, &out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
