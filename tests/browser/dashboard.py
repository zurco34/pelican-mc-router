"""Run via go test -tags=browser. Only connect to the Go test listeners."""
import os
import sys
from pathlib import Path
from tempfile import TemporaryDirectory

from playwright.sync_api import expect, sync_playwright


origin, empty, unavailable = sys.argv[1:]
key = "pelican-mc-router-theme"
screenshots = os.environ.get("DASHBOARD_SCREENSHOTS")
errors = []


def capture(page, name):
    if axe_path := os.environ.get("DASHBOARD_AXE"):
        page.evaluate(Path(axe_path).read_text())
        violations = page.evaluate("""async () => (await axe.run(document, {
            runOnly: {type: 'tag', values: ['wcag2a','wcag2aa','wcag21aa','wcag22aa']}
        })).violations.map(v => [v.id, v.nodes.map(n => n.target)])""")
        if violations:
            errors.append((name, violations))
    if screenshots:
        page.screenshot(path=Path(screenshots) / (name + ".png"), full_page=True)


def open_profile(driver, profile):
    context = driver.chromium.launch_persistent_context(
        profile, headless=True, color_scheme="dark",
        viewport={"width": 1440, "height": 900},
        permissions=["clipboard-read", "clipboard-write"],
    )
    page = context.pages[0]
    page.set_default_timeout(5000)
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.on("console", lambda msg: errors.append(msg.text) if "Content Security Policy" in msg.text else None)
    page.on("request", lambda req: errors.append("external request")
            if not req.url.startswith((origin + "/", empty + "/", unavailable + "/")) else None)
    track_initial_scheme(page)
    return page


def track_initial_scheme(page):
    # Inspect the resolved scheme at the first animation frame with styles.
    page.add_init_script("""
        requestAnimationFrame(function inspect() {
          if (!document.querySelector('style')) return requestAnimationFrame(inspect);
          window.initialScheme = getComputedStyle(document.documentElement).colorScheme;
        });
    """)


def scheme(page, theme, resolved, initial=False):
    expect(page.locator("#theme-toggle")).to_have_value(theme)
    expect(page.locator("html")).to_have_css("color-scheme", resolved)
    if initial:
        page.wait_for_function("window.initialScheme !== undefined")
        assert page.evaluate("window.initialScheme") == resolved, "wrong theme on first frame"


def fits(page):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth"), "horizontal overflow"


def dashboard(driver, profile):
    page = open_profile(driver, profile)
    page.goto(origin + "/dashboard")
    assert not errors, errors
    theme = page.locator("#theme-toggle")
    scheme(page, "system", "dark", True)
    page.emulate_media(color_scheme="light")
    scheme(page, "system", "light")
    theme.select_option("dark")
    page.reload()
    scheme(page, "dark", "dark", True)
    capture(page, "overview-dark")
    theme.select_option("light")
    page.emulate_media(color_scheme="dark")
    scheme(page, "light", "light")
    capture(page, "overview-light")

    page.locator(".skip").focus()
    page.keyboard.press("Enter")
    expect(page.locator("main")).to_be_focused()
    page.locator("#nav-toggle").focus()
    page.keyboard.press("Enter")
    expect(page.locator("#nav-toggle")).to_have_attribute("aria-expanded", "false")
    page.keyboard.press("Space")
    expect(page.locator("#navigation")).to_be_visible()
    with page.expect_request("**/api/v1/dashboard/reconcile") as request:
        page.locator("#reconcile").click()
    assert request.value.method == "POST"
    assert request.value.headers["x-pelican-mc-router-csrf"] == "1"
    expect(page.locator("#reconcile-result")).to_contain_text("completed")

    page.get_by_role("link", name="Minecraft Servers").click()
    scheme(page, "light", "light", True)
    rows = page.locator("tbody tr:visible")
    expect(rows).to_have_count(6)
    capture(page, "servers-light")
    theme.select_option("dark")
    capture(page, "servers-dark")
    search = page.locator("#inventory-search")
    state = page.locator("#inventory-filter")
    for query in ("BIRCH", "864dbf45", "25568", "birch.example.test"):
        search.fill(query)
        expect(rows).to_have_count(1)
        expect(rows.first).to_contain_text("Birch Valley")
    search.fill("192.0.2.15")
    expect(rows).to_have_count(2)
    state.select_option("suspended")
    expect(page.locator("#no-results")).to_be_visible()
    page.locator("#clear-filters").click()
    expect(search).to_be_focused()
    for value, name in (("excluded", "Creative"), ("suspended", "Ember Isles")):
        state.select_option(value)
        expect(rows).to_have_count(1)
        expect(rows.first).to_contain_text(name)
    state.select_option("all")
    page.locator('[data-sort="2"]').click()
    expect(rows.first).to_contain_text("Lobby")
    page.locator('[data-sort="2"]').click()
    expect(rows.first).to_contain_text("Ember Isles")
    page.locator('[data-copy="birch.example.test"]').click()
    expect(page.locator("#copy-feedback")).to_contain_text("Copied")
    assert page.evaluate("navigator.clipboard.readText()") == "birch.example.test"

    page.get_by_role("link", name="Birch Valley").click()
    scheme(page, "dark", "dark", True)
    expect(page.locator("main")).to_contain_text("864dbf45-39a1-4add-85d6-fd27f9cfdfe4")
    expect(page.locator("main")).to_contain_text("birch.example.test")
    capture(page, "details-dark")
    page.locator("nav").get_by_role("link", name="Routes").click()
    expect(rows).to_have_count(6)
    expect(page.locator("main")).to_contain_text("[2001:db8::24]:25570")
    expect(page.locator("main")).to_contain_text("unverified")
    capture(page, "routes-dark")
    theme.select_option("light")
    page.context.close()

    page = open_profile(driver, profile)
    page.goto(origin + "/dashboard/servers")
    scheme(page, "light", "light", True)
    page.locator("#theme-toggle").select_option("system")
    page.reload()
    scheme(page, "system", "dark", True)
    page.emulate_media(color_scheme="light")
    scheme(page, "system", "light")
    # Simulate a pre-upgrade v1.1.0 value and a second tab updating it.
    page.evaluate("key => localStorage.setItem(key,'dark')", key)
    page.reload()
    scheme(page, "dark", "dark", True)
    other = page.context.new_page()
    other.goto(origin + "/dashboard")
    other.locator("#theme-toggle").select_option("light")
    scheme(page, "light", "light")
    other.close()

    for width in (1280, 1024, 820, 390, 320):
        page.set_viewport_size({"width": width, "height": 844})
        for path in ("/dashboard", "/dashboard/routes", "/dashboard/servers"):
            page.goto(origin + path)
            fits(page)
        if width == 390:
            capture(page, "servers-mobile")
    page.locator("#inventory-sort").select_option("2")
    expect(page.locator("tbody tr").first).to_contain_text("Lobby")
    page.locator("#reverse-sort").click()
    expect(page.locator("tbody tr").first).to_contain_text("Ember Isles")
    page.get_by_role("link", name="Birch Valley").click()
    fits(page)
    page.locator("#nav-toggle").click()
    page.locator("nav").get_by_role("link", name="Overview").click()
    expect(page.locator("h1")).to_have_text("Overview")
    assert page.goto(origin + "/dashboard/servers/missing").status == 404
    expect(page.locator("main")).to_contain_text("Server not found")
    page.goto(empty + "/dashboard")
    expect(page.locator("#reconcile")).to_have_count(0)
    page.goto(empty + "/dashboard/servers")
    expect(page.locator("main")).to_contain_text("No Minecraft servers")
    page.goto(unavailable + "/dashboard/servers")
    expect(page.locator("main")).to_contain_text("Inventory unavailable")

    page.add_init_script("""
      Object.defineProperty(window,'localStorage',{get(){throw new Error('blocked')}});
      Object.defineProperty(navigator,'clipboard',{value:undefined});
    """)
    page.goto(origin + "/dashboard/servers")
    scheme(page, "system", "light", True)
    page.locator("#theme-toggle").select_option("dark")
    scheme(page, "dark", "dark")
    page.locator(".copy").first.click()
    expect(page.locator("#copy-feedback")).to_contain_text("Clipboard unavailable")
    page.context.close()
    assert not errors, errors


with TemporaryDirectory() as profile, sync_playwright() as driver:
    dashboard(driver, profile)
    if os.environ.get("DASHBOARD_FIREFOX"):
        firefox = driver.firefox.launch()
        page = firefox.new_page(viewport={"width":390,"height":844}, color_scheme="dark")
        page.on("pageerror", lambda error: errors.append(str(error)))
        track_initial_scheme(page)
        page.goto(origin + "/dashboard/servers")
        scheme(page, "system", "dark", True)
        fits(page)
        page.locator("#theme-toggle").select_option("light")
        page.reload()
        scheme(page, "light", "light", True)
        page.locator("#inventory-search").fill("Birch")
        expect(page.locator("#visible-count")).to_contain_text("1 of")
        page.locator("#nav-toggle").click()
        page.get_by_role("navigation", name="Management").get_by_role("link", name="Overview").focus()
        page.keyboard.press("Escape")
        expect(page.locator("#nav-toggle")).to_be_focused()
        assert not errors, errors
        firefox.close()
