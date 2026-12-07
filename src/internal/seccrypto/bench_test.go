package seccrypto

import (
	"context"
	"crypto/rand"
	"fmt"
	"testing"
)

/* 商业数据加密性能基准：模拟工资单列表 50 行 × 15 个金额字段的读路径。 */
const (
	benchRows = 50
	benchCols = 15
)

var benchPayrollColumns = []string{
	"piecework_amount", "base_salary", "position_allowance", "attendance_bonus",
	"meal_allowance", "defect_deduction", "late_deduction", "advance_deduction",
	"gross_amount", "social_insurance", "tax", "net_amount", "paid_amount",
	"outstanding_amount", "bonus_amount",
}

var benchPlainValue = []byte("1234.560000")

func benchDEK(b *testing.B) []byte {
	b.Helper()
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		b.Fatal(err)
	}
	return dek
}

/* benchEncryptedRows 预生成密文夹具（计时外），模拟从密文库读出的结果集。 */
func benchEncryptedRows(b *testing.B, dek []byte) [][]string {
	b.Helper()
	rows := make([][]string, benchRows)
	for i := range rows {
		rows[i] = make([]string, benchCols)
		for j := range rows[i] {
			pk := fmt.Sprintf("sheet-line-%03d", i)
			stored, err := Encrypt(dek, "bench-tenant", "payroll_line", pk, benchPayrollColumns[j], benchPlainValue)
			if err != nil {
				b.Fatal(err)
			}
			rows[i][j] = stored
		}
	}
	return rows
}

/* 基线：不加密，只做等值字符串拷贝。 */
func BenchmarkPayrollRowsPlainBaseline(b *testing.B) {
	rows := make([][]string, benchRows)
	for i := range rows {
		rows[i] = make([]string, benchCols)
		for j := range rows[i] {
			rows[i][j] = string(benchPlainValue)
		}
	}
	b.SetBytes(int64(benchRows * benchCols * len(benchPlainValue)))
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		out := make([][]string, benchRows)
		for i := range rows {
			out[i] = make([]string, benchCols)
			copy(out[i], rows[i])
		}
		_ = out
	}
}

/* 单字段解密（不含信封解析/密钥缓存）。 */
func BenchmarkDecryptField(b *testing.B) {
	dek := benchDEK(b)
	stored, err := Encrypt(dek, "bench-tenant", "payroll_line", "row-1", "gross_amount", benchPlainValue)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if _, err := Decrypt(dek, "bench-tenant", "payroll_line", "row-1", "gross_amount", stored); err != nil {
			b.Fatal(err)
		}
	}
}

/* 单字段加密（含随机 nonce 生成与 base64 编码）。 */
func BenchmarkEncryptField(b *testing.B) {
	dek := benchDEK(b)
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if _, err := Encrypt(dek, "bench-tenant", "payroll_line", "row-1", "gross_amount", benchPlainValue); err != nil {
			b.Fatal(err)
		}
	}
}

/* 批量裸解密：跳过 Service 的版本解析与密钥缓存，只做 Decrypt 本身。 */
func BenchmarkPayrollRowsDecryptRaw(b *testing.B) {
	dek := benchDEK(b)
	rows := benchEncryptedRows(b, dek)
	b.SetBytes(int64(benchRows * benchCols * len(benchPlainValue)))
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for i := range rows {
			pk := fmt.Sprintf("sheet-line-%03d", i)
			for j, col := range benchPayrollColumns {
				if _, err := Decrypt(dek, "bench-tenant", "payroll_line", pk, col, rows[i][j]); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
}

/* 仅信封版本解析 + 密钥缓存命中，隔离 Service 层开销。 */
func BenchmarkMaterialCacheHit(b *testing.B) {
	dek := benchDEK(b)
	svc := NewService(&benchProvider{dek: dek}, nil, &benchKeyStore{}, defaultTTL)
	ctx := context.Background()
	rows := benchEncryptedRows(b, dek)
	if _, err := svc.Material(ctx, "bench-tenant", KeyTypeDEK, 1); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for i := range rows {
			for j := range rows[i] {
				v := EnvelopeKeyVersion(rows[i][j])
				if _, err := svc.Material(ctx, "bench-tenant", KeyTypeDEK, v); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
}

/* 完整读路径：模拟 RowCrypto.FromSecure → Service.DecryptField（信封版本解析 + DEK 内存缓存命中 + AES-GCM + AAD）。 */
func BenchmarkPayrollRowsDecryptViaService(b *testing.B) {
	dek := benchDEK(b)
	rows := benchEncryptedRows(b, dek)
	svc := NewService(&benchProvider{dek: dek}, nil, &benchKeyStore{}, defaultTTL)
	ctx := context.Background()

	/* 预热密钥缓存，测量稳态（生产稳态下同样为缓存命中）。 */
	if _, err := svc.Material(ctx, "bench-tenant", KeyTypeDEK, 1); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(benchRows * benchCols * len(benchPlainValue)))
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for i := range rows {
			pk := fmt.Sprintf("sheet-line-%03d", i)
			for j, col := range benchPayrollColumns {
				if _, err := svc.DecryptField(ctx, "bench-tenant", "payroll_line", pk, col, rows[i][j]); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
}

/* 完整写路径：模拟 RowCrypto.ForSecure → Service.EncryptField。 */
func BenchmarkPayrollRowsEncryptViaService(b *testing.B) {
	dek := benchDEK(b)
	svc := NewService(&benchProvider{dek: dek}, nil, &benchKeyStore{}, defaultTTL)
	ctx := context.Background()
	if _, err := svc.Material(ctx, "bench-tenant", KeyTypeDEK, 0); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(benchRows * benchCols * len(benchPlainValue)))
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for i := 0; i < benchRows; i++ {
			pk := fmt.Sprintf("sheet-line-%03d", i)
			for _, col := range benchPayrollColumns {
				if _, err := svc.EncryptField(ctx, "bench-tenant", "payroll_line", pk, col, benchPlainValue); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
}

const defaultTTL = 5 * 60 * 1e9 // 5 分钟，与生产一致

/* benchProvider/benchKeyStore 免去 HSM 网络往返，只测加密路径自身开销；
 * HSM 解包只在缓存失效时发生，稳态不进入请求路径。 */
type benchProvider struct{ dek []byte }

func (p *benchProvider) Provider() string { return "bench" }
func (p *benchProvider) GenerateTenantKeyPair(ctx context.Context, tenantID string, keyVersion int64) (*KeyRef, error) {
	return &KeyRef{TenantID: tenantID, KeyVersion: keyVersion}, nil
}
func (p *benchProvider) Wrap(ctx context.Context, ref *KeyRef, plaintext []byte) (string, error) {
	return "bench-wrapped", nil
}
func (p *benchProvider) Unwrap(ctx context.Context, ref *KeyRef, wrapped string) ([]byte, error) {
	return p.dek, nil
}
func (p *benchProvider) GetKeyMetadata(ctx context.Context, ref *KeyRef) (*KeyMetadata, error) {
	return &KeyMetadata{Provider: "bench", Version: 1, Status: "active"}, nil
}
func (p *benchProvider) Rotate(ctx context.Context, tenantID string, current *KeyRef) (*KeyRef, error) {
	return &KeyRef{TenantID: tenantID, KeyVersion: current.KeyVersion + 1}, nil
}
func (p *benchProvider) HealthCheck(ctx context.Context) error { return nil }

type benchKeyStore struct{}

func (s *benchKeyStore) LoadTenantKey(ctx context.Context, tenantID string, keyType KeyType, version int64) (*TenantKeyRecord, error) {
	return &TenantKeyRecord{
		TenantID: tenantID, KeyVersion: 1, KeyType: keyType, Provider: "bench",
		WrappedKey: "bench-wrapped", KeyWrapRef: "bench:v1", Status: "active",
	}, nil
}
