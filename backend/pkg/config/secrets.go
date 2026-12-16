package config

// SecretsConfig defines the mounted directory used by bounded secret readers.
// Secret values are never configured through this structure.
type SecretsConfig struct {
	EncryptionKeyDirectory string `mapstructure:"encryption_key_directory"`
	Directory              string `mapstructure:"directory"`
	BootstrapTokenName     string `mapstructure:"bootstrap_token_name"`
}
