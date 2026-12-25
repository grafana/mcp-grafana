FROM httpd:2.4-alpine@sha256:5f1037c652aeef1cba075073b478cccb3427c3926acf939f838f3eba33425b34

# git-http-backend ships in the git-daemon subpackage, not git itself.
RUN apk add --no-cache git git-daemon

COPY httpd.conf /usr/local/apache2/conf/httpd.conf
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

EXPOSE 80
ENTRYPOINT ["/entrypoint.sh"]
