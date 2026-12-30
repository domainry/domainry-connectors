package development

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

const wechat = "payment/wechat_pay"
const alipay = "payment/alipay"

// The local merchant and platform generate independent test credentials.
// Neither key is serialized into the transaction or delivered to the browser.
type walletSigner struct {
	platform *rsa.PrivateKey
	merchant *rsa.PrivateKey
	public   string
}

func newWalletSigner(pair string) (*walletSigner, error) {
	platform, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	pub, err := x509.MarshalPKIXPublicKey(&platform.PublicKey)
	if err != nil {
		return nil, err
	}
	keys := &walletSigner{platform: platform, public: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))}
	if pair == wechat {
		keys.merchant, err = rsa.GenerateKey(rand.Reader, 2048)
	}
	return keys, err
}
func (k *walletSigner) signature(data string) (string, error) {
	hash := sha256.Sum256([]byte(data))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k.platform, crypto.SHA256, hash[:])
	return base64.StdEncoding.EncodeToString(sig), err
}
func (k *walletSigner) headers(body []byte, now time.Time) (map[string][]string, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	value := base64.RawURLEncoding.EncodeToString(nonce)
	stamp := strconv.FormatInt(now.Unix(), 10)
	signature, err := k.signature(stamp + "\n" + value + "\n" + string(body) + "\n")
	return map[string][]string{"Wechatpay-Timestamp": {stamp}, "Wechatpay-Nonce": {value}, "Wechatpay-Serial": {"local-platform"}, "Wechatpay-Signature": {signature}}, err
}
func (w *wire) jsapi(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	in, err := readInput(r.Body)
	if err != nil || r.URL != origin+"/v3/pay/transactions/jsapi" || r.Method != "POST" || w.wallet == nil {
		return sdk.HTTPResponse{}, denied
	}
	amount := objectField(in, "amount")
	id := textField(in, "out_trade_no")
	_, err = w.state.wallet("create_native_payment_order", fields{"merchant_order_no": id, "subject": in["description"], "amount_minor": amount["total"], "currency": amount["currency"], "expires_at": in["time_expire"]})
	if err != nil {
		return sdk.HTTPResponse{}, err
	}
	raw, _ := json.Marshal(fields{"prepay_id": w.state.id("prepay")})
	headers, err := w.wallet.headers(raw, time.Now())
	w.observed = true
	return sdk.HTTPResponse{StatusCode: 200, Headers: headers, Body: raw}, err
}

func (s *state) paymentNotification(f *flow) {
	if f.Status != "success" && f.Status != "trade_success" {
		return
	}
	id := s.id("evt")
	kind := "TRANSACTION.SUCCESS"
	at := time.Unix(s.Clock, 0).UTC()
	data := fields{"appid": "local", "mchid": "local", "out_trade_no": f.ID, "transaction_id": f.Reference, "trade_state": "SUCCESS", "success_time": at.Format(time.RFC3339), "amount": fields{"total": f.Amount, "currency": "CNY"}}
	if s.Pair == alipay {
		kind = "TRADE_SUCCESS"
		data = fields{"app_id": "local", "notify_id": id, "out_trade_no": f.ID, "trade_no": f.Reference, "trade_status": kind, "total_amount": fmt.Sprintf("%d.%02d", f.Amount/100, f.Amount%100), "notify_time": at.Add(8 * time.Hour).Format("2006-01-02 15:04:05")}
	}
	body, _ := json.Marshal(data)
	s.Events = append(s.Events, event{ID: id, Type: kind, Body: body})
}
func (a *eventAdapter) walletEvent(e event, at time.Time) ([]byte, map[string][]string, error) {
	if a.pair == alipay {
		var data map[string]string
		if err := json.Unmarshal(e.Body, &data); err != nil {
			return nil, nil, err
		}
		form := url.Values{}
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(data)) {
			form.Set(k, data[k])
			parts = append(parts, k+"="+data[k])
		}
		sig, err := a.wallet.signature(strings.Join(parts, "&"))
		if err != nil {
			return nil, nil, err
		}
		form.Set("sign_type", "RSA2")
		form.Set("sign", sig)
		return []byte(form.Encode()), map[string][]string{"Content-Type": {"application/x-www-form-urlencoded"}}, nil
	}
	block, err := aes.NewCipher([]byte(a.secret[:32]))
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce := make([]byte, 9)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	value := base64.RawURLEncoding.EncodeToString(nonce)
	encrypted := gcm.Seal(nil, []byte(value), e.Body, []byte("transaction"))
	raw, err := json.Marshal(fields{"id": e.ID, "event_type": e.Type, "resource": fields{"algorithm": "AEAD_AES_256_GCM", "nonce": value, "associated_data": "transaction", "ciphertext": base64.StdEncoding.EncodeToString(encrypted)}})
	if err != nil {
		return nil, nil, err
	}
	headers, err := a.wallet.headers(raw, at)
	return raw, headers, err
}
func (k *walletSigner) merchantSecrets() map[string]string {
	return map[string]string{"merchant_private_key": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k.merchant)})), "platform_public_key": k.public}
}
