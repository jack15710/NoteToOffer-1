/* NoteToOffer marketing site — header and mobile navigation.
   English is the default static site; the language toggle is a plain link.
   No language auto-detection and no automatic redirects. */

(function () {
  "use strict";

  var header = document.querySelector("[data-header]");
  var menuBtn = document.querySelector("[data-menu-btn]");
  var mobileNav = document.getElementById("mobile-nav");
  var lastScrollState = false;

  function onScroll() {
    if (!header) return;
    var scrolled = window.scrollY > 12;
    if (scrolled !== lastScrollState) {
      header.classList.toggle("is-scrolled", scrolled);
      lastScrollState = scrolled;
    }
  }

  function setMenu(open, restoreFocus) {
    if (!menuBtn || !mobileNav || !header) return;
    menuBtn.setAttribute("aria-expanded", open ? "true" : "false");
    mobileNav.setAttribute("data-open", open ? "true" : "false");
    mobileNav.hidden = !open;
    header.classList.toggle("is-open", open);
    document.body.classList.toggle("menu-open", open);

    if (open) {
      var first = mobileNav.querySelector("a");
      if (first) first.focus();
    } else if (restoreFocus) {
      menuBtn.focus();
    }
  }

  if (menuBtn && mobileNav && header) {
    menuBtn.addEventListener("click", function () {
      var isOpen = menuBtn.getAttribute("aria-expanded") === "true";
      setMenu(!isOpen, true);
    });

    mobileNav.querySelectorAll("a").forEach(function (link) {
      link.addEventListener("click", function () {
        setMenu(false, false);
      });
    });

    document.addEventListener("keydown", function (event) {
      if (event.key === "Escape" && menuBtn.getAttribute("aria-expanded") === "true") {
        setMenu(false, true);
      }
    });

    document.addEventListener("click", function (event) {
      if (menuBtn.getAttribute("aria-expanded") !== "true") return;
      if (header.contains(event.target)) return;
      setMenu(false, false);
    });

    var mq = window.matchMedia("(min-width: 1121px)");
    var onChange = function (event) {
      if (event.matches && menuBtn.getAttribute("aria-expanded") === "true") {
        setMenu(false, false);
      }
    };
    if (mq.addEventListener) mq.addEventListener("change", onChange);
    else if (mq.addListener) mq.addListener(onChange);
  }

  onScroll();
  window.addEventListener("scroll", onScroll, { passive: true });
})();
