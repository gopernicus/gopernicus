One template per registered block type: blocks/{type}.html, rendered with a
BlockView (.Block, .Data and every View method). A plugin block "acme/hero"
lives at blocks/acme/hero.html. The theme refuses to boot while a registered
block type has no template here.
