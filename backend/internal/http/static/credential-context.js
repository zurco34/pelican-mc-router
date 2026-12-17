const secureCredentialContext = window.isSecureContext === true;
const credentialFields = document.querySelectorAll("[data-credential]");
for (const field of credentialFields) field.disabled = !secureCredentialContext;
if (credentialFields.length && !secureCredentialContext) {
  document.getElementById("credential-context-note").hidden = false;
}

function credentialValue(field) {
  const value = field?.value || "";
  if (value && !secureCredentialContext) {
    throw new Error("Open this page over HTTPS or from a loopback address to enter credentials.");
  }
  return value;
}
