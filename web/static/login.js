const form = document.querySelector("#auth-form");
const heading = document.querySelector("#auth-heading");
const description = document.querySelector("#auth-description");
const password = document.querySelector("#password");
const passwordHint = document.querySelector("#password-hint");
const submit = document.querySelector("#submit-auth");
const errorMessage = document.querySelector("#auth-error");
const loginButton = document.querySelector("#show-login");
const registerButton = document.querySelector("#show-register");
let mode = "login";

function setMode(nextMode) {
  mode = nextMode;
  const registering = mode === "register";
  heading.textContent = registering ? "Start your campaign" : "Welcome back";
  description.textContent = registering
    ? "Create your private player account."
    : "Sign in to continue your progress.";
  submit.textContent = registering ? "Create account" : "Sign in";
  password.autocomplete = registering ? "new-password" : "current-password";
  passwordHint.hidden = !registering;
  loginButton.classList.toggle("is-selected", !registering);
  registerButton.classList.toggle("is-selected", registering);
  loginButton.setAttribute("aria-pressed", String(!registering));
  registerButton.setAttribute("aria-pressed", String(registering));
  errorMessage.hidden = true;
  errorMessage.textContent = "";
}

loginButton.addEventListener("click", () => setMode("login"));
registerButton.addEventListener("click", () => setMode("register"));

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  submit.disabled = true;
  errorMessage.hidden = true;

  const body = {
    username: document.querySelector("#username").value,
    password: password.value,
  };
  if (mode === "register") {
    body.timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || "Asia/Kolkata";
  }

  try {
    const response = await fetch(`/api/v1/auth/${mode}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "same-origin",
      cache: "no-store",
      body: JSON.stringify(body),
    });
    const payload = await response.json();
    if (!response.ok) {
      throw new Error(payload?.error?.message || "Could not sign in.");
    }
    window.location.replace("/");
  } catch (error) {
    errorMessage.textContent = error.message || "Could not sign in.";
    errorMessage.hidden = false;
  } finally {
    submit.disabled = false;
  }
});
