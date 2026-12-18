function install_hyper {
    PATH_DIR=$1
    USER_HOME=$2
    USER=$3

    # --- Paquetes del entorno Hyprland ---
    #   Compositor + utilidades de sesión
    #     hyprland hyprlock hypridle   -> compositor, lockscreen, idle daemon
    #     waybar                       -> barra de estado
    #     waypaper swaybg              -> wallpaper (backend swaybg)
    #     swaync                       -> daemon de notificaciones (reemplaza dunst)
    #     fuzzel                       -> lanzador y menú dmenu (SUPER+SPACE, SUPER+V)
    #     cliphist wl-clipboard        -> historial y portapapeles de Wayland
    #     grim slurp                   -> capturas de pantalla (y selección de área)
    #     alacritty                    -> terminal (SUPER + RETURN)
    #   Multimedia / hardware
    #     playerctl                    -> control de reproducción (play/pause/next/prev)
    #     pamixer                      -> control/mute de volumen (scripts)
    #     pavucontrol                  -> mezclador GUI (on-click del módulo de audio)
    #     light                        -> control de brillo
    #     btop                         -> monitor de sistema (on-click del módulo memory)
    #   OCR (ocr-clipboard.sh)
    #     tesseract + datos spa/eng
    #   Bandeja / red / discos
    #     network-manager-applet udiskie blueman
    #     polkit-gnome                 -> agente de autenticación
    #     xdg-desktop-portal-*         -> portales (screenshare, file dialogs)
    paru -S --noconfirm --needed \
        hyprland hyprlock hypridle \
        alacritty \
        waybar waypaper swaybg swaync \
        fuzzel \
        cliphist wl-clipboard \
        grim slurp \
        playerctl pamixer pavucontrol \
        light \
        btop jq \
        tesseract tesseract-data-spa tesseract-data-eng \
        network-manager-applet udiskie blueman \
        polkit-gnome \
        xdg-desktop-portal-hyprland xdg-desktop-portal-gtk

    # Copiar las configs del entorno Hyprland al ~/.config del usuario.
    # Nota: el glob NO debe ir entre comillas o no se expande.
    sudo -u "$USER" cp -R "$PATH_DIR"/installation_folder/hyper/* "$USER_HOME/.config/"

    ask "Use greetd + tuigreet as login manager? [y/N]"
    case "$REPLY" in
        [yY]) install_greetd "$PATH_DIR" "$USER_HOME" "$USER" ;;
    esac
}

# greetd + tuigreet: lanza Hyprland directamente desde el greeter.
# El entorno de Wayland se exporta a systemd/D-Bus en autostart.lua
# (dbus-update-activation-environment), lo que evita que los portales
# se arranquen dos veces o con el entorno incompleto.
function install_greetd {
    PATH_DIR=$1
    USER_HOME=$2
    USER=$3

    paru -S --noconfirm --needed greetd greetd-tuigreet

    sudo mkdir -p /etc/greetd
    [ -f /etc/greetd/config.toml ] && sudo cp /etc/greetd/config.toml "/etc/greetd/config.toml.bak.$(date +%s)"
    sed -e "s|@HOME@|$USER_HOME|g" "$PATH_DIR/installation_folder/greetd/config.toml" \
        | sudo tee /etc/greetd/config.toml >/dev/null

    # --force reemplaza el display-manager actual (sddm, gdm, lightdm...).
    sudo systemctl enable --force greetd.service
    ok "greetd enabled (takes effect on next boot)"
}
