# Demo de proy (<= 20 s). Se regenera con un único script: ./docs/record-demo.sh
# (o a mano: `vhs docs/demo.tape` desde la raíz del repo, con vhs y ttyd en el PATH).
#
# Todo ocurre sobre repos FICTICIOS que crea docs/demo-setup.sh en un directorio
# temporal (/tmp/proy-demo), con gh y osv-scanner de mentira (sin red ni cuentas).
# Nunca se usa un repo real. HOME apunta al directorio de repos de la demo para
# que las rutas salgan cortas (~/api) y no aparezca ninguna ruta personal.

Output docs/demo.gif

Require git
Require go
Require jq

Set Shell "bash"
Set FontSize 13
Set Width 1650
Set Height 400
Set Padding 14
Set Theme "Dracula"
Set TypingSpeed 35ms
Set PlaybackSpeed 1

# --- preparación (no se ve) ---
Hide
# vhs solo admite el nombre del shell en `Set Shell`, no argumentos: se reemplaza por bash sin rc.
Type "exec bash --norc --noprofile" Enter
Type "export PS1='$ ' && DEMO=$(docs/demo-setup.sh)" Enter
Type "export PATH=$DEMO/bin:$PATH PROY_CONFIG=$DEMO/config.toml HOME=$DEMO/repos && cd ~ && clear" Enter
Sleep 1s
Show

# 0-2 s: tres repos de demo
Type "ls" Enter
Sleep 1500ms

# 2-8 s: estado global
Type "proy status" Enter
Sleep 4500ms

# 8-15 s: diagnóstico
Type "clear" Enter
Type "proy doctor" Enter
Sleep 5500ms

# 15-18 s: JSON
Type "proy doctor --json | jq '.findings[0] | {check, severity, subject}'" Enter
Sleep 3s

# 18-20 s: cierre con el resultado en pantalla
Sleep 1s
