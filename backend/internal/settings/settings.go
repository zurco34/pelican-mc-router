package settings

const (
	KeyPelicanURL        = "pelican.url"
	KeyPelicanAPIKey     = "pelican.api_key"
	KeyPelicanCiphertext = "pelican.encrypted_key"
	KeyPelicanSecretName = "pelican.secret_name"
	KeyRouterDomain      = "router.domain"
)

type Settings struct {
	PelicanURL        string
	PelicanAPIKey     string `json:"-"`
	PelicanCiphertext string `json:"-"`
	PelicanSecretName string `json:"-"`
	RouterDomain      string
}
