# Linux / development shell

`ra-launcher ui` starts the UI server and opens it in a chromeless Chrome window (`--app=`). It is the only shell
that has been run. It cannot hide the OS title bar, so the rail is drawn inside a normal window.

    ra-launcher --trust-test-root <hex printed by ra-demo> ui
