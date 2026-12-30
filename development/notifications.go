package development

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"sync"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

const localJWKS = loopback + "/scenario/keys"
const localAudience = "development-only"
const localSubscription = "projects/development/subscriptions/local"

type notificationKey func() (*rsa.PrivateKey, error)

func notificationKeys() notificationKey {
	return sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })
}
func (k notificationKey) document() (sdk.HTTPResponse, error) {
	priv, err := k()
	if err != nil {
		return sdk.HTTPResponse{}, err
	}
	encode := base64.RawURLEncoding.EncodeToString
	return reply(200, fields{"keys": []fields{{"kty": "RSA", "kid": "local", "alg": "RS256", "use": "sig", "n": encode(priv.N.Bytes()), "e": encode(big.NewInt(int64(priv.E)).Bytes())}}})
}
func (a *eventAdapter) notification(e event, at time.Time) ([]byte, map[string][]string, error) {
	priv, err := a.notificationKey()
	if err != nil {
		return nil, nil, err
	}
	claims := fields{"iss": origin, "aud": localAudience, "exp": at.Unix() + 300, "iat": at.Unix()}
	if a.pair == workspace {
		claims["email"] = "local@example.invalid"
		claims["email_verified"] = true
		claims["iss"] = "accounts.google.com"
	}
	encode := base64.RawURLEncoding.EncodeToString
	data, _ := json.Marshal(claims)
	text := encode([]byte(`{"alg":"RS256","kid":"local","typ":"JWT"}`)) + "." + encode(data)
	hash := sha256.Sum256([]byte(text))
	signature, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, hash[:])
	if err != nil {
		return nil, nil, err
	}
	token := text + "." + encode(signature)
	if a.pair == workspace {
		return e.Body, map[string][]string{"Authorization": {"Bearer " + token}}, nil
	}
	event, err := readInput(e.Body)
	if err != nil {
		return nil, nil, err
	}
	event["clientState"] = a.secret
	body, err := json.Marshal(fields{"value": []fields{event}, "validationTokens": []string{token}})
	return body, nil, err
}

// Strip local protocol material from the normalized Graph notification.
func scrubNotification(v sdk.VerifiedWebhook) (sdk.VerifiedWebhook, error) {
	var in struct {
		Value []fields `json:"value"`
	}
	if json.Unmarshal(v.Payload, &in) != nil || len(in.Value) != 1 {
		return sdk.VerifiedWebhook{}, denied
	}
	delete(in.Value[0], "clientState")
	v.Payload, _ = json.Marshal(in)
	return v, nil
}
