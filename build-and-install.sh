./build.sh
nginx-ui plugin pack ./ ../io.github.aurakomputer.filemanager-0.1.0.tar.gz
sudo nginx-ui plugin install --config /usr/local/etc/nginx-ui/app.ini ../io.github.aurakomputer.filemanager-0.1.0.tar.gz --enable
