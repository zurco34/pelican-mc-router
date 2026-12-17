"""Use real loopback Minecraft fixtures and production monitoring/HTTP/UI."""
import json
import os
import sys
from pathlib import Path
from playwright.sync_api import sync_playwright, expect

operator, viewer, _ = sys.argv[1:]
with sync_playwright() as driver:
    browser = driver.chromium.launch()
    page = browser.new_page(viewport={"width": 1440, "height": 1000})
    page.set_default_timeout(6000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.goto(viewer + "/dashboard/diagnostics")
    expect(page.locator("[data-diagnose]")).to_have_count(0)
    assert page.request.post(viewer + "/api/v1/servers/java-online/diagnostics", headers={"X-Pelican-MC-Router-CSRF":"1"}).status == 403
    page.goto(operator + "/dashboard/diagnostics")
    expect(page.locator("#diagnostics-table")).to_contain_text("Paper 1.21")
    expect(page.locator("#diagnostics-table")).to_contain_text("4 / 20 players")
    for state in ("online", "offline", "unknown"):
        expect(page.locator(f'tr[data-state="{state}"]')).to_have_count(1)
    expect(page.locator("main")).to_contain_text("Proxy-network and end-to-end connectivity are unverified")
    expect(page.locator("main")).to_contain_text("infrared files")
    expect(page.get_by_role("table", name="Route differences", exact=True)).to_contain_text("192.0.2.44")
    page.locator("#diagnostics-filter").select_option("offline")
    expect(page.locator("#diagnostics-table tbody tr:visible")).to_have_count(1)
    page.locator("#diagnostics-filter").select_option("all")
    page.locator("#diagnostics-search").fill("no match")
    expect(page.locator("#diagnostics-no-results")).to_be_visible()
    page.locator("#diagnostics-search").fill("")
    assert page.request.post(operator + "/api/v1/servers/java-online/diagnostics").status == 403
    with page.expect_navigation():
        page.locator('[data-diagnose="java-online"]').click()
    expect(page.locator('tr[data-state="online"]')).to_contain_text("Survival")
    assert page.request.post(operator + "/api/v1/servers/java-online/diagnostics", headers={"X-Pelican-MC-Router-CSRF":"1"}).status == 429
    with page.expect_download() as download:
        page.get_by_role("link", name="Export sanitized report").click()
    data = Path(download.value.path()).read_text()
    assert json.loads(data)["network"] == "control_plane"
    for sensitive in ("java-online", "example.test", "Survival", "Paper"):
        assert sensitive not in data
    for theme in ("light", "dark"):
        page.locator("#theme-toggle").select_option(theme)
        if axe := os.environ.get("DASHBOARD_AXE"):
            page.evaluate(Path(axe).read_text())
            violations = page.evaluate("""async () => (await axe.run(document, {
              runOnly: {type:'tag',values:['wcag2a','wcag2aa','wcag21aa','wcag22aa']}
            })).violations.map(v => [v.id,v.nodes.map(n=>n.target)])""")
            assert not violations, violations
        if output := os.environ.get("DIAGNOSTICS_SCREENSHOTS"):
            Path(output).mkdir(parents=True, exist_ok=True)
            page.screenshot(path=str(Path(output)/("diagnostics-" + theme + ".png")), full_page=True)
    for width in (390, 320):
        page.set_viewport_size({"width":width,"height":844})
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    page.goto(viewer + "/dashboard/monitoring")
    expect(page.get_by_role("heading", name="Monitoring history")).to_be_visible()
    page.locator("#history-server").select_option("java-online")
    expect(page.locator("#history-graphs canvas")).to_have_count(5)
    expect(page.locator("#history-feedback")).to_contain_text("History retained")
    page.locator("#history-table summary").click()
    expect(page.locator("#history-table tbody")).to_contain_text("100%")
    for window in ("1h", "24h", "7d", "30d"):
        page.locator("#history-range").select_option(window)
        expect(page.locator("#history-feedback")).to_contain_text("History retained")
    for width in (320, 390, 1440):
        page.set_viewport_size({"width": width, "height": 844})
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth"), page.evaluate("Array.from(document.querySelectorAll('main *')).filter(e => e.getBoundingClientRect().right > innerWidth).map(e => [e.tagName,e.id,e.getBoundingClientRect().right]).slice(0,15)")
    assert page.request.get(viewer + "/api/v1/monitoring/history?range=90d").status == 400
    assert page.request.get(viewer + "/api/v1/monitoring/history?server_id=unavailable").status == 404
    if output := os.environ.get("DIAGNOSTICS_SCREENSHOTS"):
        page.screenshot(path=str(Path(output) / "monitoring-history.png"), full_page=True)
    assert not errors, errors
    browser.close()
